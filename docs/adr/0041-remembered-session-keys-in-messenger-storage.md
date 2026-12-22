# 0041. Remember 24-hour session keys in Messenger localStorage with a shared-device warning

## Status

Accepted

## Context

Ledger ruling 7e kept browser storage (`localStorage`, `sessionStorage`, `indexedDB`, and cookies) out of every page, and ADR 0040 held 24-hour browser chat session keys in page memory alone. While that prevented keys from surviving a reload on a shared computer, it also meant a returning mobile or desktop visitor on a personal device lost their 24-hour session key whenever the browser reloaded or discarded a background tab. Each return forced another tap on the quick-start card and minted a fresh key against the per-address hourly key limit (5 per hour by default).

Issue #324 records Sev's approval for a targeted exception to ledger ruling 7e: allow Public AI Messenger (`/messenger`) to remember an expiring 24-hour session key in `localStorage` under explicit user control with a plain-language shared-device warning and a one-tap Forget control, while keeping permanent developer keys, `#k=` hand-off keys, owner keys, and all other pages strictly out of browser storage.

## Decision

- `web/chat/messenger.html` adds a checkbox on the `#quick-start` card, checked by default, labelled `"Remember this 24-hour session on this device"`, paired with the plain-language warning `"Stored in this browser for up to 24 hours. Uncheck on a shared or public computer."`
- 401 session-ended recovery offers the same remember choice when starting a new session.
- All `localStorage` access in `web/chat/messenger.js` lives inside one isolated helper block (`readStoredSession`, `saveStoredSession`, `clearStoredSession`) keyed by `ct.messenger.session.v1`, wrapped in `try`/`catch` so restricted or private browser contexts fall back cleanly to page memory.
- `saveStoredSession` writes `{ key, expires_at }` only when `POST /api/keys` with `{ accept: true, session: true }` returns an `expires_at` timestamp and the remember checkbox is checked. Permanent developer keys pasted into `#key`, keys handed off in `#k=` fragments, and box owner keys stay out of `localStorage`.
- On `/messenger` load without a `#k=` fragment, `readStoredSession` checks `ct.messenger.session.v1`. When `Date.parse(expires_at) > Date.now()`, Messenger restores the session key into page memory, hides `#quick-start`, marks the session active, and focuses `#message`. When the stored entry is expired or malformed, `readStoredSession` removes it immediately and shows `#quick-start`.
- Any HTTP 401 response (`forgetSessionEnded` or `forgetKey`) clears `ct.messenger.session.v1` immediately.
- While a session key is active, the toolbar button reads `"Forget session"` beside `"Session active"`, clearing both `localStorage` and page memory and returning immediately to `#quick-start`.
- `TestPageKeepsToCSP` (`web/web_test.go`) remains unchanged: `localStorage`, `sessionStorage`, `indexedDB`, and `document.cookie` remain banned on the landing page, dashboard, badges, donate, leaderboard, showcase, hero, and security pages.
- `TestChatKeepsToCSP` (`web/messenger_test.go`) continues to ban `sessionStorage`, `indexedDB`, and `document.cookie` everywhere, bans `localStorage` in every chat file outside `web/chat/messenger.js`, and pins `web/chat/messenger.js` to the three scoped `SESSION_STORAGE_KEY` calls (`getItem`, `setItem`, `removeItem`).

## Consequences

- Returning visitors on phones and personal computers keep chatting across reloads and background tab eviction for up to 24 hours without minting extra keys or hitting the hourly key limit.
- Visitors on a shared or public computer see an explicit warning before accepting, can uncheck Remember to keep the session key in page memory alone, or can tap `"Forget session"` at any time to clear `localStorage`.
- Any XSS on the apex origin could read `ct.messenger.session.v1` from `localStorage` while a remembered 24-hour session key is stored; the strict Content-Security-Policy (`script-src 'self'`, zero inline scripts, zero HTML sinks) and the 24-hour expiry cap limit the blast radius, and permanent developer keys and owner keys remain absent from browser storage.
- `TestPageKeepsToCSP` and the scoped `localStorage` check in `TestChatKeepsToCSP` prevent accidental storage creep across the rest of the site.

## Options turned down

- Storing session keys in `sessionStorage`: clears when a mobile browser closes a tab or opens `/messenger` from a fresh tap, leaving the repeated-minting problem unsolved on phones.
- Remembering permanent developer keys or `#k=` hand-off keys in `localStorage`: puts long-lived credentials or box owner keys into persistent browser storage, widening exposure far beyond a 24-hour session.
- Leaving the checkbox unchecked by default: leaves most mobile visitors re-minting keys across tab reloads and bumping into the 5-keys-per-hour limit.
- Opening `localStorage` broadly across all pages: weakens ledger ruling 7e unnecessarily; scoping the exception to Messenger's three-call session helper preserves the invariant everywhere else.
