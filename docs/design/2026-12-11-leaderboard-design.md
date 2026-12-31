# Community Leaderboard: design

Date: 2026-12-11. Status: approach chosen by Sev; design awaiting Sev's approval.

Update 2026-12-11: Sev moved the Genesis deadline to the end of 31 December 2026, Vancouver time. The text below keeps the earlier 16 December date as history.

Update 2026-12-28: the pages get the look of the Showcase, which draws each box as a computer, lit while the box is online. The rows of both boards carry two more fields for it, `status` (online, paused or offline) and `hardware` (`os` and `gpu`), as the box's public card has them. A box with no connection to the gateway is offline and keeps the hardware of its last card. A box that has sent no card has both texts empty.

Update 2026-12-28, the new year: new computers are welcome all year, so the status line drops "Recruitment: OPEN" and "CLOSED". Until the Genesis deadline it reads "Founding players: N | Join by 31 December 2026 to be one of them", with the day from the new field `founding_until`. After it, it reads "Founding players: N | New computers welcome". A free place can no longer be won then, so the "Awaiting player" rows go and `slots` is the number of founding players. "Insert compute to join" stays, since it invites a computer to the network.

Update 2026-12-28, the arcade: the page stands in the frame of ADR 0082. The window over the founding players is called "Hall of Fame", and "Insert compute to join" is a window of its own. The first three founding players stand on a podium as their own computers (ADR 0083), and each row of both boards has its computer and the word Awake or Asleep. A row whose status did not come has the dark computer and no word. A line over the founding players offers the next place, such as "Place 16 is free", with a lime button, so whoever opens the page can join from its first screen. After the deadline, before the scores come and without scripts, the line says "There is room for your computer." Below the boards every computer that `/api/heroes` lists has an arcade machine, in the order they joined, with the line that praises it, so whoever is on neither board is on the page too. A machine shows two lines of a long name and has the whole name as its title. The last machine is free and leads to the form. A computer that the steward takes off the front page (`feature-off`) keeps its rows here and has no machine. The boards are read every 5 seconds and the machines every 30.

Update 2026-12-29: after the Genesis deadline and until 31 March 2027 the status line reads "Founding players: N | Join by 31 March 2027 for the First Light badge", and the line over the founding players offers the same badge (ADR 0098). It comes from the new field `joining` and goes with it: from 1 April "New computers welcome" and "There is room for your computer." stand there again. The Hall of Fame stays the list of the founding players.

## Intent

A Community Leaderboard page in the site's late-1990s look (mock-up: "Community Leaderboard.exe", Hall of Fame, founding players), live for the Vancouver AI Meetup on Wednesday 16 December 2026. It honours the first producers, shows what each box contributes, and invites the room to join. It builds on the badges and the ledger that exist.

## Decisions (Sev, 2026-12-11)

- Two parts: a Hall of Fame of founding players in the order they joined, and a live contribution board from the ledger.
- Each row is an enrolled box with its display name. A person appears through a box they enroll.
- A player's class comes from the box's badges; Sev can set a title instead over SSH.
- Live before the Tuesday 15 December 18:00 freeze.

## Design (calls for Sev to check are marked "call")

- **Page** `/leaderboard`, a window titled "Community Leaderboard" with working title-bar buttons, linked from the site nav, the dashboard and /badges.
- **Hall of Fame: Founding Players.** The boxes holding the Genesis Member badge, in enrollment order, numbered 01, 02, 03 and on, with gold, silver and bronze marks on the first three. Seven rows show at least (call: the mock-up's seven); rows without a box read "Awaiting player". The status line reads "Founding players: N | Recruitment: OPEN" until the Genesis deadline (the end of 16 December 2026, Vancouver time), then "CLOSED", from the same deadline the badge uses.
- **Player class.** A title Sev sets (`deploy/admin.sh title BOX "Infra Architect"`, at most 24 characters; `title BOX --clear` removes it) wins; otherwise the box's highest badge in this order (call): Public AI Supporter, Network Node, Compute Provider, GPU Contributor, Genesis Member. Each row also shows the 24×24 icons of the badges it holds.
- **Live board: Top Contributors.** Boxes ranked by calls answered (the calls badges count: 2xx, not test, keys other than the box's own owner key), then tokens served, with hours online beside them; the top ten (call); test and disabled boxes left out. It refreshes on the dashboard's cadence.
- **Invitations.** "Insert compute to join" with two buttons, "Share your computer" (the share form) and "Get an API key" (the key form), using the site's own names for them (call: the mock-up's "Contribute GPU" and "Join Network" become the site's names). A dismissible "New Player Detected" box: "Ready to power the future? Your GPU could help build Public AI." with "Yes!" (the share form) and "Tell me more" (How it works).
- **API** `GET /api/leaderboard`: founding rows (rank, box, display name, class, badges, enrolled_at), contributor rows (rank, box, display name, calls, tokens, hours online), the status and hardware of each row's box (update of 28 December), the founding count, slots and whether recruitment is open. Cached like /api/stats.
- **Look.** Built from the site's windows and pixel fonts; no Microsoft marks (no Start flag, "My Computer", "Network Neighborhood" or "Recycle Bin"); trophy marks drawn in CSS or with the existing icon pipeline.

## Constraints

House prose rules on every visible word; CSP `script-src 'self'`; createElement and textContent only; every script in `ourScripts`; ./check.sh and ./check.sh browser pass; no name of a person appears unless it is a box's display name its producer entered.

## Non-goals

Rankings by money or tokens held; people without a box; anything about consumers.
