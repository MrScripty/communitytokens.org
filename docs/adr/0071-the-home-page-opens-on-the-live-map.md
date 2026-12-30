# 0071. The home page opens on the live map

## Status

Proposed. Amended by ADR 0072: a list of every box takes the place of the count.
Amended by ADR 0075: recent activity stands beside the map, with a read of its own
in the same poll. Amended by ADR 0079: the page around the map is new, the computers have faces,
and on a phone Join the Community is below the first screen.

## Context

The home page opened on a drawing of five computers. The proof that the network
runs, the dashboard's map of boxes, was a click away, and a first-time visitor
had to know to go there. April and Ryan proposed a home page that opens on the
live network (#451). #314 asks for a record before a large change to this page.

The map lives in `web/network-map.js` (ADR 0060). It moves, zooms, reads other
gateways and labels each box with its declared place. A home page needs the
names people know, on the first screen of a phone.

## Decision

- **One map, two pages.** The home page draws with the same
  `createNetworkMap`, given `alone: true`. It shows this gateway and its boxes
  where the map opens. It has no controls and reads no other gateway, so the
  page keeps every wheel turn, key and finger, and its `connect-src` stays as it
  was. The dashboard's map is unchanged.
- **Names first.** Alone, the map leaves places to the dashboard, breaks a long
  name at a hyphen before it shortens one, and draws at most 14 boxes, online
  ones first. A drawing under 600 px wide holds at most 8, and leaves out the
  offline ones while any box is online. The line under it counts the boxes left
  out, and the summary for screen readers names every box. A key to online and
  offline shows while an offline box is drawn.
- **Three figures from `/api/stats`:** boxes online, calls today and Community
  Tokens served in all. A figure the API leaves out is a dash.
- **One read every ten seconds** of `/api/boxes` and `/api/stats`, while the tab
  is visible. The dashboard reads every two. The box list is about 50 KB for 14
  boxes and goes out uncompressed (#288), and this page has more visitors. The
  same read feeds the key form's examples, which had a reader of their own.
- **Old figures say so.** When a read fails, what it gave before stays, and a
  line names the part that is old and gives the time it is from. With the boxes
  unread, no call looks under way on the map. Before the first answer the page
  says it is waiting, to a screen reader too.
- **The first screen** holds the map, the figures, Try Public AI, Join the
  Community and Share Compute, from 1920x1080 to 360x740. On a phone the menu
  folds behind a button, the title bar alone carries the site's name, and the
  three paths share a row. On a laptop's low window the head is smaller. Other
  pages keep their head, whose wordmark is their title.
- **The drawing** moves to How it works.

## Consequences

- An open home page costs the gateway about 55 KB every ten seconds until #288.
- On a phone the menu takes one more tap. Without scripts it stands open.
- Where someone asked for reduced motion, the headline stands on three lines and
  can push the figures or the three paths under the first screen.
- As the network grows past 14 boxes, the home page shows a part of it. Which
  boxes it shows follows the order of `/api/boxes`.
- Recent activity (#452), links from a box to its Hero Profile (#453) and the
  people online (#454) are left for their own changes.

## Alternatives considered

- A second, smaller drawing for the home page: two drawings to keep in step.
- The dashboard's map with its controls: a wheel or a finger on the first screen
  would meet a map that moves, and the controls take the names' room.
- Every box on a phone: at 14 boxes, five had no name.
