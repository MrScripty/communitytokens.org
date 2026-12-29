# 0098. A badge tells of the day a computer joined

## Status

Proposed. It builds on ADR 0082 (the frame) and amends two lines of others: ADR 0079, where the share door names the
last day for founding members, and ADR 0083, where a founding member has a laurel on the wall. Sev
settled the name "First Light" on 29 December 2026.

## Context

Genesis Member goes to every computer that joined by the end of 31 December 2026, Vancouver time. The pages offered it
by the clock, and from the new year on they had nothing to offer whoever joins. On 29 December 2026 Sev asked for a
new badge for the computers that join from January to March 2027. Genesis Member stays as it is.

## Decision

- **First Light goes to a computer that joined from 1 January to 31 March 2027,** both days in Vancouver time. Its
  sign is a window that looks out on the sun between the two peaks north of the city. Sev chose the window from three pictures.
- **Both badges have one rule.** In `internal/badges/badges.json` such a badge has a last day (`year`, `month`, `day`)
  and may have a first one (`from_year`, `from_month`, `from_day`). `joinRule` in `internal/gateway/joining.go` compares them
  with the moment the box was created. The days of one badge begin at the second in which those of the other end, so a
  computer holds one of them (`TestJoinDays`).
- **A box keeps the day it joined.** It keeps it through a new enrollment with its owner key and under a new display name. A box
  that left, or whose name was released, joins on the day it comes back, as it always was with Genesis Member.
- **A computer joins when its owner presses Confirm,** by the clock of the gateway that it joins. Midnight in Vancouver is
  07:00 UTC on both days: British Columbia keeps UTC-7 all year since 2026, and the gateway carries the zone's data
  with it.
- **The pages show the days of badges as days in Vancouver,** on the Hero Profile and on the dashboard's cards. They
  showed the reader's own day before, so a reader in Tokyo saw a Genesis Member of the evening of 31 December
  awarded on 1 January 2027. `CT.dayOf` writes them at a fixed UTC-7, since an older browser has UTC-8 for
  Vancouver in winter (`TestJoiningDays`).
- **The badge comes at enrollment,** and the sweep at each start gives it to every box that joined within its days before
  the release arrived. Each gateway does this for its own boxes.
- **The pages change by the gateway's clock.** A release that is live before midnight needs no deploy at midnight.
  `joinBadge` is the badge of the moment, and from 1 April 2027 there is none:

  | Place | Reads |
  |---|---|
  | The share door and the plaque of the landing page | written by the gateway for each request. The script takes a line away once its last day is over, on a page that stayed open |
  | `/badges` | `last_day` and `over` of `/api/badges`, which lists such a badge from its first day on. Until its last day it lies in the case in front, and then on the shelf "From the first days" |
  | The leaderboard | `joining` of `/api/leaderboard`: the id, the label and the last day |
  | The rooms and the Hero Profiles | the badges on the card. `CT.joinedOf` in `web/common.js` has the picture for the wall |

- **The Hall of Fame stays the list of the founding players.** The profile of a computer with First Light says "First
  Light Hero", where a founding one has its number.
- **The new badge has words of its own.** They compare it with no other badge and say of none that it is over.
  `TestJoiningWords` holds them to it. Once Genesis Member's day is over the landing page leaves it out.
- **The lines on the front page leave both badges out,** since the last line of a hero says when it joined.

## Consequences

- A further badge of this kind is an entry in the manifest with its rule, a picture for the wall, and a place in
  `web/badges.js`.
- An older release runs on the database after a rollback. It leaves the award of a badge that it does not know off its
  pages and keeps the row, so the badge is back with the next release.
- `newFakeClock`, the clock of the gateway's tests, starts on 15 April 2027 in place of 15 January, when joining
  brings no badge.
- `founding_until` and `recruitment_open` of `/api/leaderboard` keep their meaning.

## Options turned down

- **A later last day for Genesis Member.** The pages have promised 31 December 2026 to everybody who joined.
- **A first day on `/badges` before it comes.** A badge that nobody can have yet would stand beside the one that
  a visitor can have today.
- **A list of these computers on the leaderboard.** Every computer has its machine there, in the order they joined.
