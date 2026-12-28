# 0079. The landing page is the network at night

## Status

Proposed. It amends ADR 0071: the page around the map is new, and the map's
computers have faces. It amends ADR 0075 (the place of the Recent Activity window
and its number of lines), ADR 0066 (the page shows no game in a frame) and ADR 0077
(the page has the showcase's look and its shelf).

## Context

The landing page was 7,200 px tall. A first visitor met a live map, a long
explanation, two long forms and a list of builds, and the line that says what the
site is ran past in a ticker. The showcase next door (ADR 0077) looked better than
the front door. Sev asked for "another world-class polish on the landing page" with
the new boxes in place of the old section, and chose this look and its wording from
three mock-ups on 28 December 2026. The design is
`docs/design/2026-12-28-landing-page-at-night-design.md`, with pictures in
`docs/design/landing/`.

## Decision

- **The showcase's look.** The page loads `showcase.css`, `entries.css` and a sheet of
  its own, `home.css`, in place of `style.css`. Like the showcase's sheets it may draw
  shadows and gradients, and `TestShowcaseSheets` holds it to the other rules. The
  taskbar and the Start menu are the showcase's. The parts in the taskbar are those of
  this page, and the two for the forms open them.
- **What it is, first.** The first screen has the headline "AI that runs on computers
  people share", the live map, its three figures and Try Public AI, which needs no
  sign-up. On a laptop the other three ways in and Recent Activity stand there too. On
  a phone the taskbar has Share and Key, and Join the Community is further down.
- **The games stand under the map.** The gateway writes the page for each request with
  `html/template`, as it writes `/showcase`: our entries in the order of `entries.json`,
  the four newest live entries of makers, then the empty box where a form takes one. When
  the store cannot be read, ours stay. The featured stories and the player of Box
  Fighters left the page, since the showcase has both.
- **The page holds no frame.** `/` has the site's own policy, without the `frame-src` of ADR 0066.
- **Recent Activity has five lines, and three on a phone or a low screen.** The rest is
  on the dashboard.
- **The computers have faces.** `createNetworkMap({ alone: true })` draws a smile for a
  box that is online, an open mouth while the API says that a call is under way or has
  told of one it answered, and closed eyes for one that is offline. The key, the lines
  and the summary for screen readers also give the status. The dashboard's map has no
  faces.
- **Each form shows one step at a time.** The two forms stand behind doors, one of them
  open at most. Sharing a computer has four steps, and getting a key has two. The
  answer to a field opens the step that holds it. What was typed stays when somebody
  goes back, closes the door or opens the other one. A command that waits goes on
  waiting behind a closed door. `/#share-your-computer` and `/#get-an-api-key` open
  their door, also from an invite link. The list of gateways (ADR 0063) stands in the
  second step, "Where will it join?". Every field kept its id and its rules, and the
  protocol of the enrolment is unchanged.
- **One lime wire** runs from the gateway on the map through the sign, the shelf and the
  steps to the community hall. `home.js` draws the part above the sign, because its way
  depends on where the map puts the gateway. The rest is in `home.css`.
- **Our own files go out packed.** `web.Handler` sends the site's style sheets, scripts
  and fonts with gzip to a browser that takes it, on every page. Each is packed once,
  when it is first asked for, and has a weak ETag. Pictures and the vendored engine go
  out as they are.
- **A limit on the weight.** The first screen may weigh 900 KB on a laptop and 700 KB on
  a phone. `TestHomeWeight` measures both.
- **Two pictures moved.** The banner and the picture of the relay were on this page and
  in the README. They are in `docs/img/` now, for the README alone.

## Consequences

- On 28 December 2026 the first screen weighed 581 KB at 1440x900 and 488 KB at 390x844,
  and without gzip the page would have been over both limits.
- `/api/boxes`, the page's main cost while it stays open, still goes out as it is (#288).
- Two pages share the shelf's templates and `showcase.css`, so a change to a box shows on
  both.
- A visitor on a phone scrolls to find Join the Community, which ADR 0071 had on the
  first screen.
- The two forms, the map and the slide buttons of the shelf need the script. The words,
  the boxes and the links work without it, and each form says what it needs.
- The dashboard, the messenger and the other pages keep the grey windows on blue, so the
  site has two looks until they follow.
- The steps stay out of the browser's history: Back leaves the page, as it does anywhere.
- A reload forgets the steps and what was typed, as it did before.

## Options turned down

- **The community desktop:** the blue page, tidied. It is the least change, and the step
  from it into the showcase is abrupt.
- **The street:** a building front with doors. It has the most charm, and the map loses
  its room.
- **Each step in the browser's history.** Its Back button would then walk through the form
  where on any other page it leaves.
