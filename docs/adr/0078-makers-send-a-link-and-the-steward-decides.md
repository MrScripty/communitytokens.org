# 0078. Makers send a link to their game or app, and the steward decides

## Status

Proposed

## Context

Sev, 27 December 2026: "we also want to be a platform for community games". The
Showcase page becomes a shelf of games and apps, which the pull request for that
page records in ADR 0077. A maker from outside had no way onto it.
`POST /api/showcase` publishes a page at once, from a box's owner or a vouched
key, and such a page runs no scripts (ADR 0064), so a game cannot be one.

Sev decided that anyone may send a link, that Sev approves each one, and that a
game need not use community computers. The site has no accounts, and ADR 0003
keeps the operator's powers off the web.

The design is
`docs/design/2026-12-27-showcase-of-games-and-apps-design.md`.

## Decision

- **A link, with a picture and words.** The maker hosts the game or the app. The
  gateway stores the address and never opens it.
- **An ordinary key is the maker's identity.** It needs no vouch. A key that
  expires and a box's owner key are refused, because the maker needs the same key
  again to read the answer.
- **Every version sent has a REVISION**, and waits in the table
  `showcase_entries`. A decision names the revision the steward looked at. When a
  newer version took its place meanwhile, the decision fails and names the newer
  one.
- **The live version stays until the next one is approved.** An approval replaces
  it in one transaction. The maker can take the entry down at once.
- **The steward decides with admin commands**, over SSH as with every other act:
  `showcase-queue`, `showcase-picture`, `showcase-approve`, `showcase-ask`,
  `showcase-decline`, `showcase-decline-key` and `showcase-remove`. The maker
  reads the state and the reason with their key.
- **The strip "Played by community computers" is the steward's to give**, with
  `--pool`, after seeing the game call them. The maker's claim shows in the queue
  alone. A new address drops the strip.
- **The gateway makes the picture it serves.** It opens the PNG or JPEG that was
  sent, one at a time and within limits, and writes a new file of 720x960. What
  the original file held beside the picture is left behind.
- **A name belongs to the first key that sent it**, for good, removed or not.
  The names of our own games and the words the routes use are reserved. A title,
  a name or a maker that claims to be Community Tokens or the Foundation is
  refused.
- **Limits stand in the transaction that writes the row**: 3 waiting and 10 sent
  in 24 hours for a key, 5 waiting from a network address, 100 waiting in all and
  500 live. The same transaction refuses a key that was disabled meanwhile.
- **Sends in progress have limits of their own**, since each holds megabytes: 2
  for a key, 4 for a network address and 16 in all, and a body has a minute to
  arrive.
- **What goes away is forgotten in steps.** The picture and the network address go
  with the decision to decline, the removal or the replacement, and the text 30
  days later. The row stays with its name, key, state and times. The network
  address of an approved version or of one sent back goes with that decision too.
  The store runs SQLite with `secure_delete`, which writes zeros over what a row
  drops. SQLite otherwise leaves the old bytes in the file, and a backup copies
  them.
- **One gateway takes entries.** `ct-gateway serve` does with
  `--showcase-entries`, and it is off by default. The others refuse with the hub's
  address and list none. The units leave the flag out until the page has a form.

## Consequences

- Sev's time bounds how fast the shelf grows. A full queue tells makers so.
- A site can change after it was approved. `docs/operations.md`, "The showcase
  queue", has a monthly look at every live address.
- Whoever loses the key writes to Sev, who can take the entry down. The name stays
  with the lost key.
- A disabled key's entries stay live until `showcase-remove`, and its maker can no
  longer read the reasons.
- A maker who gives an entry another name before its approval sends it under the
  new name. One transaction puts it in the queue and removes the version under the
  old name, so a rename needs no free place at the limits on what waits. When an
  approval of the old name comes first, the rename is refused and the approved
  version stays. The old name stays taken.
- `secure_delete` holds for the whole database, so each delete and each shorter
  row writes a little more.
- The strip has no command of its own to take it off. A new address or a removal
  does.
- The gateway sends the steward no message. Someone has to look at the queue.
- Copies of a removed entry stay in the backups for up to 407 days (ADR 0061).
- At its limits the table holds about 90 MB of pictures, which each deploy's copy
  of the database repeats on the server's disk.
- An earlier release of the gateway opens a database that has the table, and
  leaves it alone.

## Options turned down

- **Our own games alone.** That makes a shelf, and Sev wants a platform.
- **Uploads that we host.** Strangers' code on our servers needs a sandbox, limits
  and moderation of its own. The table leaves room for it.
- **Publish first and look later.** The first visitor to a bad link would be the
  one who finds it.
- **An admin page on the site.** ADR 0003 keeps operator tokens off the web.
- **A vouch before sending.** A newcomer knows no box owner, and every entry is
  looked at anyway.
- **Email addresses for the answers.** The site would hold personal data that it
  has no other use for.
- **The maker's word for the strip.** It is a claim about our network, so someone
  has to see it.
