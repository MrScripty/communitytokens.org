# Every page in one look: implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** every page of the site stands in the look that the Showcase and the landing page began: a pixel city at night, with windows, buttons, a Start menu and a taskbar after Windows 98 in front of it. All pages go live on the same day, in one pull request.

**Architecture:** `web/frame.go` and `web/frame.html` write the head, the Start menu, the street and the taskbar of each page. `web/frame.css` draws the parts of the interface, and each page adds a sheet and a world of its own. A page's file holds its `<main>`.

**Tech stack:** Go `html/template`, plain JS and CSS, chromedp tests.

**Decisions:** ADR 0082 (the frame), 0084 (the dashboard), 0092 (wrong addresses and robots), 0093 (BrowserNode's library), 0094 (the parts of the interface). ADR 0081 and 0083 hold for the heroes.

## Global constraints

- Every figure from the API, declared or counted as definition of done item 6 says; a dash where one is missing.
- Text from the API or a maker goes in through `textContent` or `html/template`. The page policy is no looser than on main.
- Words and ids that a test holds stay. A test is changed only where the page moves what it checks, and the replacement checks at least as much.
- Text is 16 px or more, contrast 4.5:1, and a thing to press 24 px or more, 44 px for a button on a phone.
- First screen: at most 1.5 MB on a laptop and 700 KB on a phone.
- Widths from 320 to 2560 px: each word whole, and all of it inside the right edge.
- Motion only for visitors who take it, and one pause for all pages.
- With scripts off a page shows what works without them.

---

### Task 1: The frame

- [x] Templates, sheet, script and the tests that find each framed page by itself: ids, headings, links, widths, contrast, weight, windows, menu, pause.
- [x] The Showcase, the landing page and Security move first.

### Task 2: The parts of the interface

- [x] Frames, title bars, buttons, fields, status bars and menus after Windows 98 in `frame.css` alone. Each change stays only where a blind comparison preferred it (ADR 0094).
- [x] The lime light belongs to the boxes on the shelf.

### Task 3: The pages, each on a branch with a review of its own

- [x] Support: lending a computer has as much room as giving money.
- [x] BrowserNode.exe: one model and one button first; the library for the graphics chip comes with the first model.
- [x] Badges: lit cases, with names in place of picture descriptions.
- [x] Leaderboard: an arcade, with the name of each box as the maps show it.
- [x] Heroes: a room for each computer in the directory, and one form of date.
- [x] Dashboard: nine windows, one list of the computers and the card of the one in view.
- [x] Wrong addresses: a page with ways on; `/robots.txt` and `/sitemap.xml`.
- [x] Messenger: a house at night, on the site and on each box's own address.

### Task 4: One way in

- [x] Chat on a card and on a Hero Profile opens the messenger with that computer, where a visitor starts without an API key.
- [x] One Start menu with the same fourteen places on every page.
- [x] The joining steps have a command for a PC, and send the page from a phone to the computer that is to be shared.

### Task 5: Faults that walks and reviews found

- [x] Two people walk the whole site, on a phone's screen and on a laptop's.
- [x] Two people review the branch: the messenger on both versions, and the code. `test/browser/messenger_reach_test.go` holds what they found out of reach.
- [x] The messenger on a low screen, in a room on a phone, with a wrong key, before the start, with computers that do not chat, and while the gateway is away.
- [x] Robots may read what a page in the sitemap needs to draw itself.

### Task 6: Records

- [x] The ADRs, the architecture pages, the demo script and this plan say what is built.
- [x] Pictures of every page at 390 and at 1440 px.
- [ ] Sev reviews the pull request by its pictures.
- [ ] The next change moves the palette out of `web/style.css`, where the badge composer, the art tools and the test of the icons read it, and deletes the rest.
- [ ] A workflow runs the browser stage, so that GitHub sees what guards the scripts and the contrast.

### Task 7: Seen on the live site

- [x] On a first visit the figures come ahead of the pictures on the landing page, the dashboard, Heroes and in the messenger, and the first screen keeps its place (`TestFirstVisit`, `TestFirstVisitStandsStill`).
- [x] An early answer serves one call in Chrome and in Safari's engine, and a tab from the background asks anew (`TestEarly`, `TestFirstVisitLater`).
- [x] The rooms of the messenger fill a wide window (`TestMessengerRoomFills`).
