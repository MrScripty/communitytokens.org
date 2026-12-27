# 0072. A box on the map opens its Hero Profile

## Status

Proposed. It amends ADR 0071: a list of every box takes the place of the count of
boxes a drawing leaves out. It amends ADR 0060: a double-click on a box opens its
profile, where it zoomed in before.

## Context

People recognize names on the map of boxes and had nowhere to go from there: a
box was a picture, and pressing it did nothing (#453, proposed by April and
Ryan). The map also moves: a mouse drags it, two fingers pinch it, and the arrow
keys pan it (ADR 0060). On the home page it stays put (ADR 0071).

## Decision

- **A box is a link** to `/hero/<box>`, on both pages, so opening it in a new tab
  works as on any link. Its computer and its name both take the press. The space
  round the computer is at least 24.5 px each way at any zoom, or reaches to
  where the next box's begins.
- **A drag opens nothing.** A press that moves the map by 4 px or more is a drag,
  as before. A press on a box leaves the focus on the map, so its keys go on working.
- **A peer's box leads to the peer:** `<its address>/hero/<box>`, in a new tab,
  with no referrer. The address is the one the hub's steward approved (ADR 0063),
  and the name is checked as a box name. It never opens a page here for a box of
  the same name.
- **A browser tab stays a picture.** It has no Hero Profile.
- **The keyboard has a list.** Tab passes the boxes on the map: a stop for each
  would be a long way through, and the arrow keys move the map. On the home page
  a list under the drawing holds every box, online ones first, as links with their
  status. It also takes the place of the count of boxes a phone's drawing leaves
  out. While it is open its rows keep their places. On the dashboard the cards of
  this gateway's boxes are that list, and a link before the map leads to them. A
  peer's boxes are on the peer's own dashboard, which Visit opens.

## Consequences

- A press on the dashboard's map leaves the dashboard, as the cards' profile
  links do. A key typed there is gone, as on any page change.
- A peer on an older version may lack the page its boxes lead to.
- The map stays one picture to a screen reader, with its summary in words. The
  links are in the list and on the cards.
- Chromium before version 136 ignores `rel` on a link inside a drawing, so there
  a peer's page can reach the tab that opened it. Peers are ones the hub's
  steward approved, and `Referrer-Policy` still sends them no referrer.
