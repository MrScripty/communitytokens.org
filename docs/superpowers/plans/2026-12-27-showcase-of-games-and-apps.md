# Showcase of games and apps: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Turn `/showcase` into the front door for games and apps, and give Sev a queue to approve the ones other makers send.

**Architecture:** Our own entries are a JSON file embedded in the `web` package. Entries from makers are rows in SQLite, one per version sent, decided with admin commands. The gateway writes each entry's page head on the server, and the page's scripts draw the rest.

**Tech stack:** Go standard library, SQLite, plain HTML, CSS and JavaScript, chromedp for browser tests.

**Spec:** `docs/design/2026-12-27-showcase-of-games-and-apps-design.md`

Pull request A is the page (part 1). Pull request B is the queue (part 2). They share the names in this plan and touch separate files, so they can be built side by side. Parts 3 to 5 get tasks once A and B are merged.

## Global constraints

- House prose rules hold for every word on the page, in docs and in comments. Canadian spelling.
- Every figure is detected, declared or counted. No likes, ratings, play counts or invented makers.
- Credits, letter for letter: "Sev Geraskin and April Ai" on Vancouver Pixels, Solnechnogorsk Pixels and Bear, Bunny & Lizard; "Sev Geraskin" on Box Fighters, Project Picket, Battlehorn and Wisdom Orb.
- Entries on community computers stand first, with the strip "Played by community computers".
- The first screen loads under 1.5 MB at 1440 px and under 700 KB at 390 px.
- Play is on the first screen at 1440x900, 1024x768 and 390x844.
- Text 16 px or more, targets 24 px or more, contrast 4.5:1, no sideways scroll from 320 to 1920 px, no motion under `prefers-reduced-motion`.
- Volunteers' box names stay off the game pages, pictures included. Stories and guides keep the credits they have.
- The page promises only what is built: Add yours is absent from A.
- The gateway never opens an entry's address.

## Review focus

1. An entry with odd text (HTML, right-to-left marks, a title in two alphabets, 60 wide letters): shown as typed, inside its box.
2. A picture that is huge once decoded, cut short, rotated by its camera, or a PNG named as a JPEG: refused or put right, with memory bounded.
3. A new version sent while Sev looks at the old one: the approval of the old revision fails and names the new one.
4. The key of an entry's maker is disabled or its limit is reached: a plain answer, and the live entry stays until Sev removes it.
5. JavaScript off, or `/api/showcase` down: the games' boxes, titles and Play links are still in the HTML.

---

# Pull request A: the page with our own games

Branch `feat/showcase-games-and-apps`. The look is the finished mock-up, copied to `docs/design/showcase/` as pictures.

### Task A1: our entries as data

**Files:** create `web/entries.json`, `web/entries.go`, `web/entries_test.go`; modify the `go:embed` line and `types` in `web/web.go`; add `web/img/showcase/`.

**Interfaces, produced:**

```go
type Computer struct{ Kind, Chip, Plays string } // "Mac", "Apple M5", "Repair Bear"
type Entry struct {
	Name, Kind, Title, Line, Address, By string // Kind: "game" or "app"
	Verb                                 string // Play, Watch or Talk
	Pool, Paid, InPage                   bool
	About, Made                          []string // paragraphs
	Computers                            []Computer
	Seen                                 string   // the day Computers was read, 2026-12-27
	Cover, Wide                          string   // paths under /img/showcase/
	Pictures                             []Picture
}
type Picture struct{ Src, Alt string; W, H int }
func Entries() []Entry
func EntryNamed(name string) (Entry, bool)
```

- [ ] Test `TestEntries`: seven entries in the order Vancouver Pixels, Box Fighters, Bear, Bunny & Lizard, Battlehorn, Solnechnogorsk Pixels, Project Picket, Wisdom Orb; each credit equals the constraint above; each address is `https` and under `app.communitytokens.org`; each picture exists with its true width and height and non-empty alt text; `InPage` is true for Box Fighters alone; no string holds a box name from the credits of the stories.
- [ ] Run it and see it fail, write the data and the loader, see it pass, commit.

### Task A2: a page for each entry, with a head that can be shared

**Files:** create `web/entry.html`, `internal/gateway/showcase_entry.go`, `internal/gateway/showcase_entry_test.go`; modify `internal/gateway/api.go` (route and policy switch).

**Interfaces, produced:** `func EntryPage(h EntryHead) []byte` in `web`, with `type EntryHead struct{ Title, Line, URL, Image string; ImageW, ImageH int; Body template.HTML }`; route `GET /showcase/{name}`.

- [ ] Tests: `/showcase/box-fighters` answers 200 with the entry's `<title>`, `og:title`, `og:description`, `og:url`, `og:image` (absolute, PNG or JPEG) and `twitter:card`; its Play link and text are in the HTML without a script; an unknown name and `/showcase/` answer 404; a title holding `<script>` comes out escaped; the policy of `/showcase/{name}` carries the same `frame-src` as `/showcase`; `HEAD` works; a gateway on another domain writes its own address.
- [ ] Fail, implement with `html/template`, pass, commit.

### Task A3: the Showcase page

**Files:** rewrite `web/showcase.html`, `web/showcase.js`; create `web/showcase.css`; modify `web/web_test.go` (`TestShowcaseGalleryLayout`, `TestPlayLiveCard`, `TestNoShadowsOrMotionUnasked`), `web/window_buttons_test.go` if a window changes.

- [ ] Tests first: the boxes of `Entries()` are in the served HTML, written by the server in the same way as A2, in order, pool entries first; tabs All, Games, Apps, Stories and guides filter by keyboard and pointer and keep their state in the address (`?show=games`); the stories and guides still come from `/api/showcase`, with their sandboxed preview, their credits and the existing media rules; a failed read says so and leaves the games; the style test reads `showcase.css` too and allows shadows and gradients there, still refusing motion outside `prefers-reduced-motion: no-preference`.
- [ ] Opening: the city, the house and the wire replay one recorded moment, with its date in the window ("From the city, 27 December 2026"). Pause motion is remembered. Motion stops out of sight.
- [ ] Letters: B and G read correctly in every name, on covers and in live text. A changed font file carries its licence and a name of its own, as the font's licence asks.
- [ ] Fail, implement from the mock-up, pass, commit.

### Task A4: the browser tests

**Files:** rewrite `test/browser/showcase_test.go`; keep `showcase_media_test.go` passing; create `test/browser/entry_test.go`.

- [ ] At 320, 390, 768, 1024, 1440 and 1920 px: no sideways scroll; Play on the first screen where the constraint says; boxes in order; a box lifts on focus and hover and its page opens; Play opens the game's address in a new tab with `noopener`; Box Fighters plays in the page; reduced motion leaves no running animation; the bytes of the first screen stay under the limits (count them in the test's own server); with scripts off the boxes and links are there.

### Task A5: records

- [ ] `docs/adr/0077-the-showcase-is-a-shelf-of-games-and-apps.md` (Proposed; amends 0066, and names the shadow rule), `docs/design/showcase/` pictures under 400 KB each, `docs/architecture` pages that list routes and policies, the OpenStreetMap and open data credits that the city's picture needs, `LICENSE-ARTWORK` when it lists folders.

---

# Pull request B: the queue

Branch `feat/showcase-queue`. Visitors see no change: `serve` gets the flag `--showcase-entries`, off by default and absent from the units until part 3.

### Task B1: the table

**Files:** modify `internal/store/store.go`; create `internal/store/entries.go`, `internal/store/entries_test.go`.

**Interfaces, produced:**

```go
type ShowcaseEntry struct {
	Revision, Name, KeyID, Kind, Title, Line, Address, By, Made, State, Reason, IP string
	Pool, Paid, ClaimsPool                                                       bool
	Cover                                                                        []byte
	CoverType                                                                    string
	SentAt, DecidedAt                                                            time.Time
}
// States: waiting, live, ask, declined, removed, replaced.
func (s *Store) SendShowcaseEntry(ctx context.Context, e ShowcaseEntry, lim EntryLimits) error
func (s *Store) LiveShowcaseEntries(ctx context.Context) ([]ShowcaseEntry, error) // no covers
func (s *Store) LiveShowcaseEntry(ctx context.Context, name string) (ShowcaseEntry, error)
func (s *Store) ShowcaseEntriesOf(ctx context.Context, keyID string) ([]ShowcaseEntry, error)
func (s *Store) ShowcaseQueue(ctx context.Context) ([]ShowcaseEntry, error)
func (s *Store) DecideShowcaseEntry(ctx context.Context, revision, state, reason string, pool bool, at time.Time) (ShowcaseEntry, error)
func (s *Store) RemoveShowcaseEntry(ctx context.Context, name, keyID string, at time.Time) error // keyID "" is Sev
func (s *Store) PruneShowcaseEntries(ctx context.Context, before time.Time) error
```

- [ ] Tests: a second version of a waiting entry marks the first `replaced`, and deciding the first returns `ErrStale`; approving a version of a live entry replaces it in one transaction; a new address clears the strip; a name belongs to its first key for good, removed or not; a declined or removed row has no cover and, 30 days on, no text, while the name stays taken; every limit below is checked in the same transaction as the insert; two sends at once cannot pass a limit together.
- [ ] Limits: 3 waiting a key, 10 sent a key in 24 hours, 5 waiting an address, 100 waiting, 500 live.

### Task B2: the picture

**Files:** create `internal/gateway/entry_cover.go`, `internal/gateway/entry_cover_test.go`.

**Interfaces, produced:** `func normalCover(raw []byte) (out []byte, ctype string, err error)`

- [ ] Tests: PNG and JPEG up to 2 MiB pass, judged by content; other types, a cut file, and more than 24 megapixels are refused before decoding; a JPEG's turn (EXIF orientation 1 to 8) is applied; the result is 720x960 (3:4, centre crop, scaled down only, small pictures padded on the site's navy), at most 150 KB, and holds no metadata; one picture is decoded at a time, and a call that waits more than 5 s answers busy. A fuzz test never panics.

### Task B3: the checks on words and addresses

**Files:** create `internal/gateway/entry_checks.go`, `internal/gateway/entry_checks_test.go`.

- [ ] `func cleanEntry(in entryInput) (store.ShowcaseEntry, error)`: title 1 to 60 characters, line 1 to 140, by 1 to 60, made 0 to 2,000 with line breaks kept; control and direction characters come out (reuse `cleanBanterText`); address `https`, at most 300 characters, no login, port, IP address or own domain (reuse `proto.PublicHost`); name from the title, `^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`; reserved: our seven names, `entries`, `mine`, `new`, `add`; a title or maker that claims "Community Tokens" or "Economy of Wisdom" is refused after folding case, spaces and look-alike letters.
- [ ] `func mixedAlphabets(s string) bool` marks a line in the queue.

### Task B4: the routes

**Files:** create `internal/gateway/entries.go`, `internal/gateway/entries_test.go`; modify `internal/gateway/api.go`, `cmd/ct-gateway/main.go`.

- [ ] The routes of the spec's Data section. Without `--showcase-entries`, sending answers 404 with the hub's address, and the reads give an empty list. Keys: an enabled ordinary key; an expiring key, a box's owner key and a node's token are refused with their reason. JSON only, 3 MiB. Covers are served with their revision in the address and `Cache-Control: public, max-age=31536000, immutable`, `nosniff`, and no other content type than the stored one. `mine` gives state and reason and never the address of the network.
- [ ] A tick is required for "it is mine to show and follows the Community Rules".
- [ ] Logs name the revision and the state, and none of the words sent.

### Task B5: Sev's commands

**Files:** modify `internal/gateway/admin.go`, `deploy/admin.sh` (header), `docs/operations.md`; create `internal/gateway/admin_entries_test.go`.

- [ ] `showcase-queue`, `showcase-picture REVISION`, `showcase-approve REVISION [--pool]`, `showcase-ask REVISION "REASON"`, `showcase-decline REVISION "REASON"`, `showcase-decline-key LABEL "REASON"`, `showcase-remove NAME`. The queue prints terminal-safe text, the address in full, the maker's claim of community computers, and a mark for mixed alphabets. Approving a replaced revision fails and names the one that waits. `showcase-picture` writes the file to standard output and refuses a terminal.
- [ ] A runbook section, "The showcase queue", with the monthly look at live addresses, covered by `TestOperationsRunbooks`.

### Task B6: records

- [ ] `docs/adr/0078-makers-send-a-link-and-the-steward-decides.md` (Proposed), the table in `docs/architecture/3-components-gateway.md`, the data and limits in `docs/architecture/6-security-privacy-and-limits.md`. The security page changes with part 3, when people can send.
