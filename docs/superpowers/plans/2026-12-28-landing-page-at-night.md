# The landing page at night: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** the landing page becomes "The network at night": the live map with smiling computers, the shelf of games under it, and two forms that show one step at a time.

**Architecture:** `web/index.html` becomes a template filled by the gateway, as `/showcase` is, and shares the shelf's templates and `showcase.css`. `web/home.css` holds what this page alone needs. `network-map.js` stays one map for two pages. `app.js` keeps its calls and ids and gains the steps.

**Tech stack:** Go `html/template`, plain JS and CSS, chromedp tests.

**Spec:** `docs/design/2026-12-28-landing-page-at-night-design.md`, pictures in `docs/design/landing/`.

## Global constraints

- Copy: the words in the spec and the mock-up, letter for letter. House prose rules (CLAUDE.md) for every other word.
- Every figure from the API; a dash where it is missing. No sample figure and no box name in the source.
- All text from the API or a maker goes in through `textContent` or `html/template`.
- Existing ids and copy of the two forms stay. A test is changed only where the spec moves what it checks, and the replacement checks at least as much.
- Page policy (CSP) no looser than today; `frame-src` leaves `/` with the Box Fighters player.
- First screen: at most 900 KB at 1440 by 900, 700 KB at 390 by 844.
- Widths 320, 360, 390, 768, 1024, 1280, 1440, 1920 and 2560: nothing past the right edge.

## Review focus

1. Somebody comes by an invite link, `/?ref=box#share-your-computer`: step 1 is open and the note that names the inviter shows.
2. The server refuses the invite code after step 3: step 2 opens with the message beside the code, and all that was typed is kept.
3. The command waits, somebody closes the door or follows a link on the page: the wait goes on, and opening the door shows it again.
4. A box has a name of 32 letters, or 30 boxes are online, or none is: the map stays readable and says so.
5. A maker's title is 60 letters, or right to left, or the store cannot be read: the shelf holds and our seven boxes stay.

---

### Task 1: The page as a template, with its shelf

**Files:** modify `web/index.html`, `web/web.go`, `web/showcase_page.go`, `internal/gateway/showcase_entry.go`, `internal/gateway/api.go`; test `web/home_page_test.go`, `internal/gateway/home_page_test.go`.

**Interfaces:** produces `func HomePage(s Shelf) []byte` in package web; `(g *Gateway) home(w, r)` on `GET /{$}`, sent with `serveWritten`; template `homeslot` or a reuse of `slot`, `guest`, `room` with the address of the form as data.

- [ ] Failing tests: `TestHomePageShelf` (seven entries in the order of `entries.json`, then at most four makers, newest first, then the empty box; the empty box links to `/showcase#add` where the gateway takes entries, to the hub's form elsewhere, and is absent where neither is); `TestHomePageGuestIsText` (a title with markup stays text); `TestHomeServesMakers`; `TestHomeWithoutStore` (ours stay); `TestHomePolicy` (`/` has no `frame-src` for the game).
- [ ] Implement; run `go test ./web ./internal/gateway -run Home`.

### Task 2: Computers with faces

**Files:** modify `web/network-map.js`, map rules in CSS; test `test/browser/home_faces_test.go`.

**Interfaces:** `createNetworkMap({ alone: true })` draws faces. A node's group carries `data-face="smile" | "open" | "asleep"`, from `status` and `in_flight`.

- [ ] Failing test `TestHomeFaces`: online smiles, a call in flight opens the mouth, offline sleeps; a change of status changes the face at the next read; a browser tab has a face too; the dashboard's map has none; with reduced motion or a pause no blink runs.
- [ ] Implement; the home page's map tests pass.

### Task 3: The page's look

**Files:** `web/index.html`, `web/home.css`, `web/showcase.css` (shared rules only), `web/style.css`; browser tests for the head, ticker, menu, map, activity, widths.

- [ ] Port the mock-up to the real markup: head, ticker with a pause that is remembered as on the Showcase, opening, sign, shelf, How it works, doors, hall, street, footer. Phone, tablet and large screens.
- [ ] The taskbar and the Start menu of the Showcase (templates `start`, `tray`, `street`'s menu, `showcase-shared.js`), with this page's parts marked as one scrolls. The mock-up was drawn before Sev asked for it, so its pictures lack it. The page ends above it, a focused field and the open forms are never under it, and a skip link or a fragment lands clear of it. The two parts for the forms open their doors. Test `TestHomeTaskbar`, at 1440 and at 390.
- [ ] The wire joins the real places of the gateway, the sign and the sections at every width.
- [ ] `TestHomeWeight`, `TestHomeWidths`, `TestHomeWire`, `TestHomeWithoutScript`.

### Task 4: The steps

**Files:** `web/app.js`, `web/index.html`, `web/home.css`; test `test/browser/home_steps_test.go`.

**Interfaces:** each door is `[data-door="share"|"key"]`, each step `[data-step]`; `openDoor(name)`, `goTo(step)` inside `app.js`.

- [ ] Failing tests for every line of the spec's "The forms" and for review focus 1 to 3, against the real gateway of the test harness: taken name, wrong code, expired code, live box, owner key, second computer, refused key, key and examples.
- [ ] Remove the featured stories and the player from `app.js`, and `CT.playLive` where its last use goes.

### Task 5: Records

- [ ] ADR 0079 "The landing page is the network at night"; ADR 0071 and ADR 0066 say that it amends them. Docs that describe the page. Links from other pages work.
- [ ] `./check.sh`, the whole browser suite, pictures at 1440 and 390.
