# 0086. Owners of boxes hand out invites, and the gateway keeps who invited whom

## Status

Proposed

## Context

Each new box needs an invite, and until now the steward alone could make one,
with `ct-gateway admin invite`. An owner could share a link, `/?ref=<box>`,
which credits their box (`boxes.referred_by`) and the badges Friend Bringer,
Seed Recruiter, Network Weaver and Growth Ambassador, and carries no code. The
friend still had to write to the steward.

Sev decided on 28 December 2026 that owners can hand out invites themselves,
and that the network keeps track of who invited whom.

The steward's invite did two more things. It kept a stranger from enrolling any
number of boxes, and it meant that the steward had a word on every computer
that answers calls.

## Decision

- **An owner makes an invite with their owner key,** at
  `POST /api/boxes/{name}/invites`. The answer shows the code once, with the
  link `<gateway>/?ref=<box>#invite=<code>`. A browser keeps what stands after
  the `#` to itself, so opening the link sends the code to no server and leaves
  it in no log. The database holds its SHA-256, and the log the first 12 digits
  of that.
- **It brings one new box, on this gateway, within 30 days.** Start checks it,
  and Confirm checks it again in the transaction that makes the box.
- **Invites grow with computers that work.** A box may invite once it has
  answered a call for another key, and then has three places. An open invite
  takes a place. The box it brought keeps the place until it answers its own
  first call for another key. An invite taken back or past its days, and a new
  box that has left the network or that the steward disabled, free theirs.
- **"A call for another key" has one meaning,** the one the badges have: served,
  no test, with a key other than the box's own owner keys.
- **All owners' invites together bring at most 50 boxes in 24 hours.** Every new
  box has places of its own after one call, so a script could turn one box into
  a thousand within minutes with three places each. This number holds the whole
  chain. Confirm counts it in the transaction that makes the box. An invite past
  it stays good for the next day. The steward's own invites are outside it.
- **The invite says who invited.** Confirm refers the new box to the inviter
  from the invite's own row, and a `referred_by` in the request changes nothing.
  The steward's invite with `?ref` works as before. Who invited a box first
  stays when it enrolls again.
- **The record outlives the boxes.** An invite keeps the name of the box that
  made it and the time that box was made. When a box leaves, the tree still
  shows it, under its inviter and above those it brought. The name's next holder
  has none of its invites and none of its friends, also when the box was taken
  off by an older release that knows no invites. For a box that came with the
  steward's invite and a link, the link is on the box's own row and goes with it.
- **An owner's invite is for a new computer.** For a taken name it counts as no
  invite, and it stays open. The owner key or the box token has to prove the
  box, the box and its key have to be enabled, and the owner key's limit on
  re-enrollment holds. A steward's invite still lets a disabled box enroll
  again. A box therefore never invites itself, and an owner's second computer is
  a box like any other, for the badges too.
- **An invite is worth what the box and the key behind it are.** `disable-box`,
  `release-name`, `rotate-owner-key` and a producer's leave end the box's open
  invites, and those of a box whose owner key is disabled bring nobody.
- **The steward holds the switches.** `owner-invites PLACES DAYS BOXES` sets the
  numbers. With 0 places owners make none, and the open ones bring nobody from
  the next request on. `invites-off BOX` takes one box's right and `invites-on`
  gives it back. With `--branch` both cover the box and every box below it in
  the tree, and `invites-off` then ends their open invites in the same
  transaction. `void-invites BOX` ends one box's open ones, and `invite-tree`
  shows who invited whom with days and first calls.
- **The routes show the public nothing more.** The inviter reads whom they
  brought, the new box's owner reads who invited them, and the steward reads
  all. Whether Hero Profiles show it is Sev's to decide later: the friend has a
  say in it as well.
- **Limits:** 10 a minute and 30 in 24 hours for an owner key, 20 a minute and
  100 in 24 hours for an address, the ones refused for want of a place included.
  An IPv6 network of 64 bits counts as one address. The owner key's limit comes
  first, so what one owner asks past it counts against nobody else at their
  address. Reading and taking back share 30 a minute for an owner key. One
  owner's invite starts 10 enrollments a minute and 40 in 24 hours.
- **Owners' invites have a table of their own,** `owner_invites`, beside the
  steward's `invites`. In that table a gateway rolled back to the release before
  would read a code that was taken back, or is past its days, as a good one. As
  it is, that release opens the database, knows no owner's code and refuses them
  all. `boxes` gains one column, `invites_off`.

## Consequences

- **A person the steward has never met can now run a box, and a box reads the
  prompts it answers.** That covers calls to its own address and calls to
  `auto`, which the gateway sends to any box that is online and able. Until now
  the steward's invite stood in front of that. The pool's rules are as they
  were. Whether a box that an owner brought should wait before it answers `auto`
  is Sev's to decide.
- **The referral badges have one gate fewer,** since the steward's code no
  longer stands before each new box. The 50 boxes a day are the ceiling for a
  whole gateway. The tree shows who brought whom, and `invites-off BOX --branch`
  ends a branch. The badge rules are as they were, and a change to them is
  Sev's.
- **A stop goes with the box's row.** After a stop the steward looks at the tree
  again.
- **The dates on badges can hint at a pair,** as with the link before.
- A friend whose computer never answers a call for another key holds a place
  until their box leaves or the steward releases its name.
- The gateway reads a box's first call from the journal each time it is asked.
  It walks that box's own calls in order and stops at the first that counts. A
  box with 100,000 calls by its own key and none by another took 137 ms, which
  is why reading has a limit.
- After a rollback the open invites answer "does not know this code", and they
  work again once the gateway is back on this release.
- **An owner makes invites at YourBox.exe,** on their box's Hero Profile, under
  the field for the owner key. The page shows a link once, keeps it in memory
  alone, and drops it with the key. The open invites and the boxes that came
  stand under it. "Invite a friend", on the Hero Profile and on the box's card in
  the dashboard, leads there. It takes the place of "Copy invite link" on both,
  which copied a link without a code. The links already sent credit their box as
  before.
- The landing page takes the code from the link into its form (ADR 0079).
- A script on the page can read the code from the address. `web/invite-link.js`
  stands first on the landing page and takes it out before another script runs.
  The browser keeps the first address in its own history, and in the navigation
  entry of `performance`, which a page cannot clear. A script from elsewhere
  could read it there, so the page itself loads none. Google's, which counts
  visits, runs in a frame with an origin of its own and reads neither (ADR 0087).
