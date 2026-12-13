# Peer Vouching (Zero-PII Community Trust)

Community Tokens provides community-level trust ("peer KYC without ID collection") by letting active enrolled box owners and gateway stewards vouch for other boxes and for consumer keys. SQLite stores only opaque box names, key identifiers, the built-in `steward` marker, and timestamps. Government IDs, legal names, email addresses, and personal profiles are kept out of storage and out of every API response.

For the decision record, see [ADR 0013](../adr/0013-peer-vouching.md). For general gateway security and limits, see [6-security-privacy-and-limits.md](6-security-privacy-and-limits.md).

## Architecture Overview

```mermaid
flowchart LR
    subgraph Community["Community Members"]
        V["Verified Box Owner (holds owner key ctk_...)"]
        C["Consumer (holds consumer key ctk_...)"]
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
| `voucher` | Enrolled box name or `steward` | Tied to an existing active box in `boxes` |
| `vouched_at` | Unix timestamp | When the vouch was granted or restored |
| `revoked_at` | Unix timestamp or `NULL` | Soft-delete preserves audit trail without keeping personal data |

Active vouch queries automatically exclude any voucher box that has been disabled (`boxes.disabled = 1`) or deleted. Disabling a compromised box immediately invalidates every vouch it issued.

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
        GW-->>Owner: 200 {count: 1, vouchers: ["alice"]}
    end

    Dash->>GW: GET /api/boxes
    GW->>DB: BoxVouchCountsAll()
    GW-->>Dash: cards with vouches count and vouched_only flag
```

Rules enforced by `internal/gateway/vouch.go`:

1. Only an active, non-disabled **owner key** (`key.OwnerBox != ""`) whose box is enabled may vouch over HTTP.
2. Self-vouching is refused (`subject_id == owner.OwnerBox` for boxes, or `subject_id == owner.ID` for keys).
3. Consumer keys can be referenced by exact `key_id` or by their unique 6-character public ledger label, so a consumer shares only their public label (never their secret `ctk_...` key) when asking a peer to vouch for them.
4. Re-vouching after revocation clears `revoked_at` and updates `vouched_at`.

### 3. Producer `--vouched-only` Access Control Flow

Producers choose their own access policy locally when starting `ct-agent`:

- **Open (default):** `ct-agent run` accepts calls from any valid key (`vouched_only: false`).
- **Vouched-only (opt-in):** `ct-agent run --vouched-only` (or persisted via `ct-agent configure --vouched-only`) sets `Card.VouchedOnly = true`.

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
        alt Caller is box's own owner OR active enabled box owner
            Proxy->>Agent: Relay request
        else Consumer key
            Proxy->>DB: CountActiveVouches("key", key.ID)
            alt count >= 1
                Proxy->>Agent: Relay request
            else count == 0
                Proxy-->>Caller: 403 Forbidden ("this box requires a community-vouched key")
            end
        end
    end
```

### 4. Revocation and Compromised-Voucher Cascade

```mermaid
flowchart TD
    A["Voucher revoked (POST /api/vouches/revoke or admin revoke-vouch)"] --> B["revoked_at = now"]
    C["Voucher box disabled (admin disable-box)"] --> D["ActiveVouchers / CountActiveVouches SQL excludes disabled boxes"]
    E["Box name released (admin release-name)"] --> F["ReleaseBox transaction revokes vouches for and by that box"]
    B --> G["Vouch count drops immediately; vouched-only boxes deny newly unvouched keys on next request"]
    D --> G
    F --> G
```

## Example Commands

```sh
# 1. Box owner vouches for another enrolled box
curl -X POST https://communitytokens.org/api/vouches \
  -H "Authorization: Bearer $OWNER_KEY" \
  -H "Content-Type: application/json" \
  -d '{"subject_type":"box","subject_id":"kk-macbook"}'

# 2. Box owner vouches for a friend's consumer key (using its public 6-char label or key_id)
curl -X POST https://communitytokens.org/api/vouches \
  -H "Authorization: Bearer $OWNER_KEY" \
  -H "Content-Type: application/json" \
  -d '{"subject_type":"key","subject_id":"abc123"}'

# 3. Producer starts a rig in vouched-only mode
ct-agent run --vouched-only

# 4. Gateway steward vouches or revokes over SSH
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
