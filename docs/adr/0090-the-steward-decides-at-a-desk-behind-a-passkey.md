# 0090. The steward decides at a desk behind a passkey, and a mail says what waits

## Status

Proposed. It amends ADR 0003 (the web gets one page with a few of the operator's powers), ADR 0078
(the gateway tells the steward, and a picture goes within 30 minutes of a decision) and ADR 0088 (how a
cover fills the front, and whose title is set on it).
Amended by ADR 0098: a request for an invite is a mail of its own, and the desk makes the steward's invites.

## Context

ADR 0078 lets anyone send an entry, and the steward decides with admin commands over SSH. The
gateway told nobody. The first outside maker sent a game, and Sev learned of it from the maker.

Sev, 28 December 2026: "send me alerts" and "everything should be done remotely from the phone or any
device. I should be able to approve and then start the pipeline to deploy the game remotely and create a
nice box for it as well and feature."

The maker hosts the game, so an approval is the deploy. The gateway holds API keys, owner keys and the
public ledger, and its unit reaches loopback alone.

The design is `docs/design/2026-12-28-steward-desk-design.md`.

## Decision

- **A mail for what enters the queue.** The gateway writes it as a file into `/var/lib/ct-alert/out`. A unit of
  its own, `ct-alert`, looks each minute and posts it to one SNS topic with an email subscription, signed with the
  server's instance role. The unit has a user of its own and cannot see the database.
- **Few mails.** One goes 30 seconds after the first new version, the next at least 15 minutes later, and at most 12
  in 24 hours. A version that still waits after a day gets one reminder. The rules are those of Prometheus
  Alertmanager.
- **The mail carries no power.** Its link opens a page that asks for a passkey. The maker's words stand below ours,
  quoted, with every link in them broken.
- **The desk stands at `steward.communitytokens.org`,** on the hub alone, with `--showcase-entries`. It is an origin of
  its own, where the site's pages, its API and the boxes' pages have no reach.
- **A passkey opens it.** WebAuthn, through `go-webauthn/webauthn`, with user verification and that host as the relying
  party. Each passkey is registered with a code of 10 minutes that `ct-gateway admin desk-code` prints. A device stays
  signed in for 30 days after its last use, so the finger is asked for once and most mails lead straight to the box. "Sign out" and
  `desk-close` end that at once, and so does removing the passkey.
- **The desk reaches the showcase alone.** It shows a version as it would stand, approves, asks, declines, dresses, puts in
  front and takes down. Its code gets an interface without keys, boxes, invites or settings. A GET changes nothing, and a POST
  has to come from the desk's own origin.
- **The approval is simple.** On a phone the first screen after the mail's link has the box, "Open the ..." and Approve. What asks for
  a second look stands above the box in short sentences. The slip, the dress, the checks and the two other answers wait below.
- **Undo for 30 minutes.** What a decision drops waits in `showcase_undo` for that time, pictures included. "Forget it now"
  deletes it sooner.
- **The gateway draws the box at approval.** It sets the title on the maker's picture in one of five letterings or none, and
  gives the side one of 48 colours that is near the picture's own. A busy picture gets a band of dusk behind the title, and a calm one stays as it is. Automatic values come first. The drawn cover is stored
  beside the maker's picture, which stays as it is, and shared links show the same box.
- **The title is for boxes.** Games, apps, interactive experiences and other projects get it. A book, a blog, music, a film and
  an artwork start with None, since their covers nearly always have the title in them. The steward may set it there too. The form
  tells whoever sends a box that we may set their title on the front.
- **The desk speaks of each category in its own words,** from `web/kinds.go`: its name, the button that opens it, the checks and the
  ready reasons. The links to a trailer and a shop stand there spelled out, as the address does, and a new one on a live entry
  asks for a second look.
- **One rule for how a cover fills a front.** On every size of box, with the strip and without it, the cover fills the front and loses
  what stands over at its edges, at most 6% of a side. The letters keep to the middle 600 by 864 pixels, which every front shows, and
  a test reads the sizes from the style sheets. A picture in a frame shows whole on a mat. The preview of a shared link does the same.
- **An entry can stand in front,** for 14 days unless Sev picks another end: first of the makers' boxes on the landing page
  and the Showcase, and as the big box of the landing page when Sev ticks it. Three may stand in front, and one of the
  landing page's four places for makers stays with the newest.
- **The terminal can do all of it too,** with admin commands that call the same functions.
- **The server's role gains one permission:** `sns:Publish` to that one topic. `deploy/aws/create-alerts.sh` gives it, and takes
  Sev's address at a prompt. The address lives at AWS alone.
- **All tables are new,** and `showcase_entries` keeps its columns.

## Consequences

- Whoever holds a session of the desk can put a bad entry on the public shelf until 30 days pass without use. Sev
  chose that: "the approval should be simple" (28 December 2026). A phone has its own lock, each decision can be taken back, and the
  desk registers no passkey without a code from the terminal. A lost phone is a reason for `desk-passkey-remove`, which ends its sessions too. An entry
  that somebody took down there comes back with Undo for 30 minutes. After that its maker sends it again, or a night's copy has it.
- A thief of a mail can read the maker's words. The link that SNS adds at a mail's foot ends the subscription for
  whoever presses it, a mail scanner too, unless the subscription was confirmed with the account's signature. So
  `create-alerts.sh --confirm` confirms it, and `--check` warns when somebody pressed the link in the mail.
- Every program on the server that reaches the metadata address can mail Sev any text. A passkey answers our host alone, so
  a false page gains nothing from it.
- The first passkey needs a terminal once. A lost phone needs it again.
- The gateway gains its first library for signing in, with nine modules behind it. They need updates.
- A declined picture stays for up to 30 minutes longer, and a night's copy can catch it. The Security and Privacy page says so.
- Live entries take up to twice the room, 75 MB more at the limit of 500.
- A rollback stops the mails, hides the desk and shows the makers' plain pictures. All of it returns with the next deploy.
- `create-backup.sh` has to know the second policy on the role that it shares.

## Options turned down

- **A link in the mail that decides on its one entry.** It is one press shorter. Mail programs, scanners and AWS would all hold a
  secret, and undo, taking down and putting in front would need another way in.
- **An admin key typed into a page.** ADR 0003 keeps such a token off the web, and a false page could ask for it.
- **Signing in with Google or GitHub.** The gateway would have to call out, and another company would hold the door.
- **The desk at `/desk` on the site's own address.** A fault in any page of the site could then reach it.
- **SES.** It sends a finer mail with a button, and needs DNS records for DKIM. The unit can change to it later.
- **An app password, or a token for GitHub, on the server.** Each can do far more than send one mail.
- **A unit that reads the queue from the database.** It would put the key hashes beside a program that reaches the internet.
- **Our own check of passkeys.** It is less code in all, and more of it is ours to get right.
- **A title laid over the picture by the page.** Shared links would show another box than the shelf.
- **Letting a program find out whether a picture has its title in it.** It would guess, and None is one press.
