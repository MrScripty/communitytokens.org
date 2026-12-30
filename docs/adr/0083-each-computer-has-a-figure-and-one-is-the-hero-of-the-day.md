# 0083. Each computer has a figure, and one is the hero of the day

## Status

Proposed

## Context

The network runs on computers that people share, and it needs more of them. The front
page shows them as names on a map. Sev asked on 28 December 2026 for the heroes to be
featured there at once, without asking each owner first: "The whole point is to feature
the heroes." An owner who minds is taken off by the steward.

A name, a place and the kind of computer are public on each card already. A front page is a
brighter light, so what it may say of a person's computer needs a rule. So does the question
of whose day it is: the pool decides who gets the calls, and one caller can make most of
them, so counts of calls say little about a person.

## Decision

**The hero of the day is the computer that has waited longest,** since its last turn or since
it joined. Calls, tokens, speed and rank play no part, so there is no title to buy and no loser
to show.

- A box is in the queue when it is enrolled, switched on, shown on the front page and no test box,
  has answered a call made with a key other than its own, and was connected at some moment of
  the last 24 hours. A box that sleeps through its turn keeps its place.
- A day begins at midnight in Vancouver, on every gateway, as the site's "today" does. The first
  request after midnight picks, and so does the badge sweep, every ten minutes, for a day that
  nobody looks at.
- The pick is stored in `hero_days` in one statement, so a restart changes nothing and two
  processes on one database agree. Each gateway has its own computers and its own hero.
- A hero that is taken off, switched off, disabled or released steps down at the next request, and
  the next in the queue has the rest of the day, which counts as its turn. Brought back the same
  day, the first one is that day's hero again.
- With nobody in the queue the day has no hero, until a box is ready.

**Every enrolled computer has a line that praises it,** made by the gateway from what it counted.
A language model writes none of it. It is the first of these that is true:

1. that it made every video of the network
2. a page of the showcase from the last 30 days that names the box and is newer than the box
3. a badge earned in the last 7 days, with its day
4. the videos, pictures or minutes of sound it made
5. its calls, from 100 on
6. the day it joined, and how soon its first call came when that was within the hour

A line holds no rank, share or failure. The badges that say what hardware a computer has stay
out of it.

**Each computer has one of three kinds,** which a page draws: `mac`, `station` for a computer with
more than one GPU, and `pc` for any other. The agent's card gives the kind. `CT.figure` in
`web/common.js` gives a page the figure of a card by the same rule, awake and asleep, plain and in the
hero's cape. A box may also have a character beside its computer. `warden` has the first one, a horned
knight.

**The landing page shows them between the games and How it works.** The lime wire runs through all of it.

- *Hero of the day*: the computer in its cape on a roof over the city, its name and place as typed, the
  day it joined, its line, "Meet this hero" and "Share yours too". The second one opens the form with the
  hero's name as the invitation, `?ref=BOX`, so the day can bring the hero a Friend Bringer. A visitor whom
  a friend sent keeps the friend's invitation.
- *Who is awake now?*: a window for every computer of the answer in the order they joined, each a link to
  its Hero Profile. The computer smiles in a lit room while its box is online and sleeps in a dark one
  while it is offline, by the reads of `/api/boxes` that the map makes every 10 seconds. `/api/heroes` is
  read once a minute. What stands in a room is what the box did: a television for videos, an easel for
  pictures, a record player for sound, a bookshelf from 1,000 calls on. A founding member has a laurel on
  the wall. The last window is free and leads to the form.
- Until the end of 31 December 2026, by the gateway's day in Vancouver, one line says that computers that
  join by then are founding members. From 1 January 2027 it offers the badge of ADR 0098, whose computers have a
  window with the morning in it on the wall.

On a phone the hero's window is one column and the windows slide in two rows. The taskbar names the part on
every wider screen, where "Games and apps" became "Games" for it, and "Showcase" since ADR 0088. On a phone it stays out: the taskbar there
has room for four parts, and the two that lead to the forms matter more.

**The heroes have pages of their own in the same picture.** `/hero` is a shop: the figure of every computer
stands in a carton on a shelf, under a lamp that is lit while its box is online, with its line on the ticket.
The hero of the day wears its cape there. The last place on the shelf is free and leads to the form.
`/hero/BOX` begins in front of that computer's window, so whoever comes from the landing page sees the same room
from close by. `web/rooms.js` furnishes it by the rule of the landing page, and `TestHeroRooms` compares the two
tables. The page has the line, the record, the days on which the computer joined and received its badges, the
stories it helped make, its badges in a case, and buttons to the heroes next door. A visitor finds "Share
yours too" under the window, with the hero's name as the invitation.

- **The place and the hardware stand in two windows.** HeroProfile.exe has the name and the place, and
  ComputerParts.exe further down has the chip, the GPU, the memory and the models. On its day a hero shows the place
  that `/api/heroes` gives, so a place that the gateway leaves out stays out of HeroProfile.exe and off its ticket too.
- **The page names a story** only when it is newer than the box, as a line does, and takes the plain verbs
  "reads", "writes" and "paints" at their word.
- **A name that no computer has** gets a room without anybody, words on what may have happened, and the shelf.
- **Both pages are one file,** `web/hero.html`, as before. It has six buttons for the taskbar, of which a visitor
  sees two in the shop and five on a computer's page.

**`GET /api/heroes` answers with the day, its hero and every computer's kind and line.** The boxes' rows
and the day's hero are read on each request. Their totals and badges come through the 2-second cache
of `/api/boxes`, and the stories and the network's count of videos are read once a minute. The answer
names no chip, GPU or memory, since a costly computer beside a small place and a first name says
where to find it. The name and the place are as the owner typed them, with one exception: when the
hero's name, or the title in its line, tells of a chip or an amount of memory ("RTX 3090", "MBP M5
32GB"), the hero's card leaves the place out. Its window keeps both, as the map and the dashboard do.

**The steward has two commands.** `ct-gateway admin feature-off BOX` takes a box out of the hero of the
day and the list, which gives the front page its windows and its lines, from the next request on.
`feature-on BOX` brings it back. Its card, its Hero Profile, its badges and its rows on the
leaderboard stay as they are. The machines below those rows are drawn from the same list as the front page's
windows, so the box has none there while it is off. It leaves the sitemap too
(ADR 0092). A release drops the choice with the box.

## Consequences

- An owner learns of the front page from the site and its security page, and can write to the steward to
  be left out.
- Six of the 15 computers of 28 December 2026 are named for a chip, so their cards as hero have no
  place. A name that only looks like a chip loses its place too.
- The title of a showcase page stands on the front page inside a line, and says which boxes made it.
  Whoever published it chose the words and the boxes, with an owner key or a vouched key. A line tells of
  it only while that key may still publish, so `disable-key`, `disable-box` and `revoke-vouch` take a
  publisher's titles off the lines within a minute. The line says "read", "wrote for" or "painted" when
  the page gives the box that role.
- While a story is newer than 30 days it comes before every other line, so the boxes that made one
  story together have lines about the same story.
- The date a box joined is public in this answer for its day as hero. The leaderboard gives it for
  founding members alone.
- With 15 computers awake each has a turn about every two weeks. In a simulated year that starts with 15
  boxes, with a join about every ten days, the five that never slept had 15 turns each
  (`TestHeroYear`).
- A story published again after another box took over a name can credit the wrong holder of the name,
  since a showcase page keeps the time of its last change alone.
- The knight goes with the name `warden` in the pages' code. When that name is released, whoever takes it
  next gets the knight too, until the code changes.
- The section needs a script. Without one it shows the free window and says why the others are missing.
- Until `/api/heroes` and `/api/boxes` have both answered, the section shows no computer, since the first
  alone knows who was taken off. What came before stays when a later read fails.

## Options turned down

- **Ask each owner first.** Sev decided against it. A page with two heroes who said yes would show little
  of the network.
- **The busiest or the fastest computer.** The pool's own choice would decide, and small laptops would
  have no day.
- **Newcomers first.** In a year with a join a day the older boxes got one turn each.
- **Chance.** A box could wait for months, and a visitor could ask why.
- **The page picks from the public lists.** Two visitors could see two heroes, and a day's pick could
  change while they look.
