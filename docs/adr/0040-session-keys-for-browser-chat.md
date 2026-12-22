# 0040. Expiring 24-hour session keys for browser chat

## Status

Accepted

## Context

`POST /api/keys` previously issued one kind of consumer key: a permanent `ctk_` key that stayed valid until an operator ran `disable-key`. For developers calling `/v1` from scripts or SDKs, a long-lived key fits well. For a first-time visitor opening Public AI Messenger on a phone or shared computer, asking them to copy, store, and paste a permanent key creates friction and increases exposure if a key leaks.

Earlier landing-page flows also handed a permanent key to `/messenger` through the URL fragment (`/messenger#k=...`). The browser records that address in its history before the page script strips the fragment. A chat flow that mints a short-lived session key directly inside `/messenger` keeps the secret out of browser history and out of `localStorage`, `sessionStorage`, `indexedDB`, and cookies.

## Decision

- `POST /api/keys` accepts an optional boolean field `"session"`. Explicit notice acceptance (`"accept": true`), the per-address hourly key rate limit, and `admin pause-keys` apply to session keys and permanent keys alike.
- When `"session": true` is sent, the gateway sets `expires_at` to 24 hours after creation (stored as Unix seconds in `keys.expires_at`, added to both `schema` and `addedColumns` in `internal/store/store.go`) and returns `"expires_at"` as an RFC3339 UTC timestamp in the JSON response.
- When `"session"` is false or omitted, `keys.expires_at` stays `NULL` and `"expires_at"` is omitted from the response; developer keys remain permanent until `disable-key`.
- `store.Key` carries `ExpiresAt *time.Time` and `IsExpired(now time.Time) bool` (true when `ExpiresAt != nil && !now.Before(*ExpiresAt)`).
- Every key authentication lookup (`proxy.go`, `unified.go`, `mcp_guard.go`, both sites in `browser_node.go`, `enroll.go`, and `vouch.go`, which also authenticates `showcase.go` and `rooms.go`) checks `IsExpired`.
- Expired keys receive HTTP 401 with `{"error":{"message":"session ended: get a new key"}}` on chat, pool, room, showcase, MCP, and browser-node endpoints, so clients can distinguish an ended session from an invalid or disabled key.
- Public AI Messenger (`/messenger`) mints session keys directly via same-origin `POST /api/keys` with `{"accept": true, "session": true}`, holds the secret in page memory alone, and offers a one-tap recovery control when a 401 reports that the session ended.

## Consequences

- First-time browser chat visitors gain an automatic 24-hour key lifetime without touching browser storage or leaving keys in URL fragments and browser history.
- Existing databases migrate cleanly on startup via `addedColumns` with `expires_at INTEGER`, leaving existing developer and owner keys permanent (`NULL`).
- Developer workflows (`POST /api/keys` with `{"accept": true}`) keep their existing response fields and permanent lifetime.
- A session key counts against the same per-address hourly issue limit as a developer key, preventing unauthenticated flooding.

## Options turned down

- Storing session keys in `sessionStorage` or `localStorage`: breaks the strict zero-browser-storage rule enforced by `TestPageKeepsToCSP` and `TestChatKeepsToCSP`.
- Issuing session keys on `/` and passing them to `/messenger#k=...`: records the key in browser history before `/messenger` can strip the fragment.
- Auto-minting a session key on page load without a tap: bypasses the explicit privacy notice acceptance required by `POST /api/keys`.
- Checking expiry only in `Proxy.key`: leaves browser nodes, vouches, rooms, showcase publishing, and owner-key enrollment proof accepting expired keys.
