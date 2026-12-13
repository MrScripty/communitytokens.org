# Peer Vouching (Zero-PII Community Trust)

Community Tokens provides community-level trust ("peer KYC without ID collection") by letting active enrolled box owners and gateway stewards vouch for other boxes and for consumer keys. SQLite stores only opaque box names, key identifiers, the built-in `steward` marker, and timestamps. Government IDs, legal names, email addresses, and personal profiles are kept out of storage and out of every API response.

For the decision record, see [ADR 0013](../adr/0013-peer-vouching.md). For general gateway security and limits, see [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md).

## Architecture Overview

```mermaid
flowchart LR
    subgraph Community["Community Members"]
        V["Box Owner (holds the box's owner key)"]
        C["Consumer (holds a consumer key)"]
        S["Gateway Steward (SSH admin CLI)"]
    end

    subgraph Gateway["ct-gateway"]
        VAPI["Peer Vouch API (/api/vouches, /api/vouches/revoke)"]
        ADM["Admin CLI (vouch, revoke-vouch)"]
        PRX["Box Proxy (vouched_only check)"]
        CARD["Cards & Status (/api/boxes, /_/status)"]
        DB[("SQLite: vouches table (zero PII)")]
    end

    subgraph Rig["Producer Computer (zero open ports)"]
        AG["ct-agent (--vouched-only optional)"]
        ENG["Local Model Server (127.0.0.1)"]
    end

    V -->|"POST /api/vouches (Bearer owner key)"| VAPI
    S -->|"ct-gateway admin vouch"| ADM
    VAPI --> DB
    ADM --> DB
    DB --> CARD
    DB --> PRX
    C -->|"POST /v1/... (Bearer consumer key)"| PRX
    PRX -->|"403 if vouched_only & unvouched"| C
    PRX -->|"Outbound TLS WebSocket"| AG
    AG -->|"Loopback HTTP only"| ENG
```

## How It Works

### 1. Zero-PII Storage Model

Each vouch row in SQLite (`internal/store/store.go`, `internal/store/vouches.go`) holds five columns:

| Column | Values | Privacy note |
|---|---|---|
| `subject_type` | `box` or `key` | Distinguishes a vouched compute box from a vouched consumer key |
| `subject_id` | Box name or opaque `key_...` id | Raw secret keys and user names stay out of this column |
| `voucher` | Enrolled box name or `steward` | A box name counts only while that box passes the check below |
| `vouched_at` | Unix timestamp | When the latest vouch was given |
| `revoked_at` | Unix timestamp or `NULL` | When the latest vouch was revoked; `NULL` while it stands |

One row holds each subject and voucher pair. A new vouch after a revoke overwrites `vouched_at` and clears `revoked_at`, so the row keeps the latest vouch time, and a revoke time only while that vouch stays revoked. The row holds no history.

A vouch counts while its voucher is `steward`, or a box that exists, is enabled (`boxes.disabled = 0`), and has no owner key or an enabled one (`boxes.owner_key_id` names a key with `keys.disabled = 0`). The three queries that count vouches (`ActiveVouchers`, `CountActiveVouches`, `BoxVouchCountsAll`) share this check. Disabling a compromised box (`ct-gateway admin disable-box`) or its owner key (`ct-gateway admin disable-key`) stops every vouch it gave from counting at the next read. `ct-gateway admin vouch` refuses a BY box whose vouches would not count: a missing or disabled box, or one whose owner key is disabled. The admin has no command to enable a key; a key enabled again in the database gets its box's vouches back.

### 2. Peer Vouching Flow (Box Owner or Steward)

```mermaid
sequenceDiagram
    participant Owner as Box Owner (alice)
    participant GW as ct-gateway
    participant DB as SQLite (vouches)
    participant Dash as Dashboard / Public API

    Owner->>GW: POST /api/vouches {subject_type:"key", subject_id:"abc123"} + Bearer owner_key
    GW->>DB: KeyByHash(owner_key) + GetBox("alice")
    alt Not an active owner key
        GW-->>Owner: 401 / 403
    else Active owner key (alice enabled)
        GW->>DB: ResolveKeyRef("abc123") -> key_bob
        GW->>DB: AddVouch("key", "key_bob", "alice", now)
        GW-->>Owner: 200 {subject_id: "abc123", count: 1, vouchers: ["alice"]}
    end

    Dash->>GW: GET /api/boxes
    GW->>DB: BoxVouchCountsAll()
    GW-->>Dash: cards with vouches count and vouched_only flag
```

Rules enforced by `internal/gateway/vouch.go`:

1. Only an enabled **owner key** (`key.OwnerBox != ""`) whose box is enabled may vouch over HTTP.
2. Self-vouching is refused in two cases: an owner key vouching for its own box (`subject_id == owner.OwnerBox`), and an owner key vouching for itself (`subject_id == owner.ID`). `ct-gateway admin vouch` refuses the same two when BY names a box.
3. Consumer keys can be named by exact key id or by their unique 6-character public ledger label, so a consumer who asks a peer for a vouch shares the label alone.
4. The answers to `POST /api/vouches`, `POST /api/vouches/revoke` and `GET /api/vouches` name the subject as the caller sent it: a caller who sent a label gets the label back, and the key id goes only to the operator and the key holder.
5. Re-vouching after revocation clears `revoked_at` and updates `vouched_at`.
6. `GET /api/vouches?subject_type=key&subject_id=<label>` answers anyone, so a key's public ledger label links to the boxes that vouched for it.

### 3. Producer `--vouched-only` Access Control Flow

Producers choose their own access policy locally with `ct-agent`:

- **Open (default):** `ct-agent run` accepts calls from any valid key (`vouched_only: false`).
- **Vouched-only (opt-in):** `ct-agent run --vouched-only` sets `Card.VouchedOnly = true` for that run. `ct-agent configure --vouched-only` and `ct-agent enroll CODE --vouched-only` save `vouched_only` in `config.json`, and every later run sends it. `ct-agent run` then prints `access: vouched keys and box owners only (--vouched-only)`, and `ct-agent status` prints `Access: vouched keys and box owners only`.
- **Enrolling again:** `ct-agent enroll CODE` keeps each producer control saved in `config.json` (`vouched_only`, `allow_tools`, `allow_endpoints`) unless the command passes that control's flag, and the card it sends carries the kept values. Enrolling again without `--vouched-only` leaves a vouched-only box vouched-only; `--vouched-only=false` turns it off. A computer with no `config.json` takes the flags as given. A `config.json` that exists but cannot be read, such as one with a typo from a hand edit, stops enroll before it redeems the code and stays as it is.
- **Versions:** ct-agent 0.1.9 is the first agent with `--vouched-only`. An older agent sends no setting, and its box stays open. The gateway enforces the setting and the agent makes no check of its own, so a gateway older than this release ignores the setting and serves the box open, for example after `deploy.sh --rollback`. The agent prints its access line whatever the gateway's release.

A vouched-only box takes three kinds of key: the box's own owner key, the owner key of any other enabled box, and a consumer key with at least one vouch that counts.

```mermaid
sequenceDiagram
    participant Caller as Caller (Bearer key)
    participant Proxy as ct-gateway Proxy
    participant DB as SQLite
    participant Agent as ct-agent (--vouched-only)

    Caller->>Proxy: POST /v1/chat/completions
    Proxy->>DB: KeyByHash(key)
    Proxy->>Proxy: Check hub.vouchedOnly(box)
    alt Box is open (vouched_only = false)
        Proxy->>Agent: Relay request
    else Box is vouched_only = true
        alt Caller holds the box's own owner key, or the owner key of an enabled box
            Proxy->>Agent: Relay request
        else Consumer key
            Proxy->>DB: CountActiveVouches("key", key.ID)
            alt count >= 1
                Proxy->>Agent: Relay request
            else count == 0
                Proxy-->>Caller: 403 Forbidden, naming the caller's key label and how to get vouched
            end
        end
    end
```

### 4. Revocation and Compromised-Voucher Cascade

```mermaid
flowchart TD
    A["Voucher revoked (POST /api/vouches/revoke or admin revoke-vouch)"] --> B["revoked_at = now"]
    C["Voucher box disabled (admin disable-box)"] --> D["Vouch queries skip vouchers whose box or owner key is disabled"]
    H["Voucher's owner key disabled (admin disable-key)"] --> D
    E["Box name released (admin release-name)"] --> F["ReleaseBox transaction revokes vouches for and by that box"]
    B --> G["Vouched-only boxes refuse newly unvouched keys on their next call; cards show the new count within 2 s"]
    D --> G
    F --> G
```

The box proxy reads the store on each call to a vouched-only box, so a revoke or a disable applies to the next call. Cards read their vouch counts at most once every 2 s (`cardAggTTL`).

## Example Commands

```sh
# The box owner's own owner key
OWNER_KEY=ctk_your_key

# 1. Box owner vouches for another enrolled box
curl -X POST https://communitytokens.org/api/vouches \
  -H "Authorization: Bearer $OWNER_KEY" \
  -H "Content-Type: application/json" \
  -d '{"subject_type":"box","subject_id":"kk-macbook"}'

# 2. Box owner vouches for a friend's consumer key (using its public 6-char label or key id)
curl -X POST https://communitytokens.org/api/vouches \
  -H "Authorization: Bearer $OWNER_KEY" \
  -H "Content-Type: application/json" \
  -d '{"subject_type":"key","subject_id":"abc123"}'

# 3. Producer starts a rig in vouched-only mode for one run, or saves the setting
ct-agent run --vouched-only
ct-agent configure --vouched-only

# 4. Producer turns vouched-only off while enrolling again
ct-agent enroll CODE --vouched-only=false

# 5. Gateway steward vouches or revokes over SSH
ct-gateway admin vouch box sev
ct-gateway admin vouch key abc123
ct-gateway admin revoke-vouch key abc123
```

## Source of Truth

- `internal/store/store.go`
- `internal/store/vouches.go`
- `internal/proto/frame.go`
- `internal/agent/agent.go`
- `cmd/ct-agent/main.go`
- `internal/gateway/vouch.go`
- `internal/gateway/proxy.go`
- `internal/gateway/hub.go`
- `internal/gateway/api.go`
- `internal/gateway/messenger.go`
- `internal/gateway/admin.go`
- `web/dashboard.html`
- `web/dashboard.js`
