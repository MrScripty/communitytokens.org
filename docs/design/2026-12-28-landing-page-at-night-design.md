# The landing page: the network at night

Date: 28 December 2026. Status: approved by Sev from three mock-ups.
Pictures: `docs/design/landing/`.

## What Sev asked for

- 27 December: replace the home page's old showcase section with the new boxes,
  "and kind of just take another world-class polish on the landing page". The
  Showcase ships first.
- 28 December, on the mock-ups: number 1, The network at night, "with smiling
  computers", which come from number 2. Its wording is approved. Box Fighters and
  the featured stories may leave the landing page, since the Showcase has both.

## Why

A first visitor meets four things on this page today: a live map, a long
explanation, two long forms and a list of builds. It is 7,200 px tall, and the
line that says what the site is runs past in a ticker. The Showcase next door now
looks far better than the front door.

## Goals

1. The first screen says what this is, shows that it runs, and has one lime
   button that needs no sign-up.
2. The games stand right under the map, as the Showcase draws them.
3. Each form shows one step at a time and opens when somebody begins.
4. Everything the page can do today still works.

Outside this change: the dashboard, the messenger, the enrolment protocol, the
other pages' look, and the pictures of the Showcase.

## Approaches

| | What | Trade-off |
|---|---|---|
| 1. The network at night (picked) | The city from the Showcase, a map window, one lime wire down the page | Closest to the Showcase; the whole page changes its look |
| 2. The community desktop | Today's blue page, tidied, with smiling computers | Least change; the step into the Showcase is abrupt |
| 3. The street | A building front with doors | The most charm; the map loses room |

## The page, from the top

1. **Head.** Logo, name, the two taglines, the menu as today, Donate. On a phone
   the menu folds.
2. **Ticker.** Its three lines, word for word. It stops with the taskbar's Pause motion
   and with a button of its own.
3. **The network now.** The window "Global Compute Network" holds the live map of
   ADR 0071, its three figures, its key, the list of every box and the link to the
   dashboard. Beside it: the headline **"AI that runs on computers people share"**
   and "Ask a question. A volunteer's computer answers."; the lime button **Try
   Public AI**, "Chat in your browser. Free, no sign-up."; Share your computer, Get
   an API key, Join the Community; and Recent Activity (ADR 0075).
4. **The Showcase.** The neon sign, which since ADR 0088 names games, apps, books and
   creative media, the awning and the shelf of the Showcase: our
   seven boxes, up to four of the newest boxes that makers sent, and the empty box
   "Your creation here". "See the whole Showcase" leads on. On a phone the shelf slides
   sideways, and a bar says which box is in sight.
5. **How it works.** Three steps on one line (You ask, The gateway passes it on, A
   shared computer answers), and the public ledger under them.
6. **Two doors.** Compute provider and AI user. Each shows what one needs and a
   button, "Begin, 4 steps" and "Begin, 2 steps".
7. **Join the Community.** The hall, "There is room at the table", GitHub, the
   players, the Compute Community Centre and its proposal, Donate.
8. **The street and the footer,** with the partners and the licences as today.
9. **The taskbar,** as on the Showcase, fixed to the bottom of the screen: Start with its
   menu, the parts of this page (Network, Showcase, How it works, Share your
   computer, Get an API key), Pause motion, the count of computers awake, and the clock.
   On a phone: Start, Network, Showcase, Share, Key. Sev, 28 December, on the live
   Showcase: "I love the new design thing when the start button for Windows at the
   bottom. Can we revamp all the pages then in the same style?"

One lime wire runs from the gateway on the map to the sign, through the shelf, How it
works and the two doors, into the hall.

## The smiling computers

- The map stays the one of ADR 0060 and ADR 0071, with its data, its layout, its
  links to Hero Profiles and its refresh. Its computers get faces on this page.
- Online: a lime screen with two eyes and a smile. Offline: a dark screen with
  closed eyes. Answering a call: the mouth is open. Each face says what the API
  says, so a face never stands for a guess.
- An online computer blinks now and then. With motion paused or reduced, all are still.
- Status is also in the key, the line's style and the summary for screen readers.
- The dashboard's map stays as it is.

## The forms

Every field, message and state of today's forms stays, with its id where a script or
a test uses it.

**Share your computer**

| Step | Holds |
|---|---|
| 1. Do you have a model running? | the four engines; Request an invite code |
| 2. Where will it join? | the gateways; the invite code; "I had this box before" with the owner key |
| 3. What is it called? | box name, display name, location; Get the command |
| 4. Run one command on it | the command, the wait, the taken name with its owner-key form, the facts of the computer, the confirmation code; then expired, or live with the owner key, the question "Why do you share it?" (ADR 0100) and the address |

- Under the steps: update a running box, the Security & Privacy FAQ, BrowserNode.exe,
  how to stop.
- A name card beside the steps fills in as somebody types.
- An answer about a field opens the step that holds it, beside the field.
- Back keeps what was typed. While a command waits, Back leaves step 4 only through
  "Start again".
- Closing the door and opening it again returns to the same step.

**Get an API key.** Step 1: the notice, the box to tick, the note. Step 2: the key, the
links, vouching, and the curl and Python examples.

**Ways in.** `/#share-your-computer` and `/#get-an-api-key` open their door on the first
step, from any page and from an invite link (`?ref=`). Other fragments work as today.

## Rules it keeps

- Each figure comes from the API; one the API leaves out is a dash (CLAUDE.md, "What
  the site shows"). The limits of a key come from `/api/site`.
- What makers send is text in a template, and their pictures come from the gateway.
- Without a script: the words, the boxes and all links work. The forms need the script
  and say so.
- Reduced motion, keyboard, 200 % zoom, forced colours and 320 px all work, and
  nothing passes the right edge.
- The first screen weighs at most 900 KB on a laptop and 700 KB on a phone.

## My calls, for Sev to check

- "How it works" gains one sentence: "Whoever shares it can read what you send." The
  mock-up said so only in the key form, and Try Public AI is now the largest button.
- Boxes that makers send show here too: the four newest, before the empty box.
- Frankfurt and Singapore show our seven boxes, and their empty box leads to the
  Showcase on communitytokens.org, as it does on `/showcase`.

## After the review of the built page, 28 December

- From 1920 px on the letters are 20 px and more, as Sev asked, since the old page had
  that. On a phone Donate may move into the menu.
- The shelf keeps full rows of four. With one, two or three boxes of makers the last of
  our seven make room, and "See the whole Showcase" has them all.
- "Yes, it is running" and "Not yet" are two flat notes. The picture draws them as cards,
  which look like things to press.
- The menu folds below 1160 px, and closed windows come back from the one taskbar. With
  "Support Public AI" and "Message the Sysop" (ADR 0089) it folds up to 1200 px.
- Under the steps for sharing a computer stands a way to the human team (ADR 0089).
