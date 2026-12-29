# A showcase of games and apps

Status: approved by Sev, 27 December 2026. Since 28 December makers choose from nine categories,
and books and creative media have shelves of their own: ADR 0088 has what changed in the tabs, the
form, the strip and the data.

## Why

Sev, 27 December 2026: "we also want to be a platform for community games", with
a gallery that is "better than them and that looks really, really good while
still preserving our unique style. World class."

The games exist and are scattered. Vancouver Pixels, Solnechnogorsk Pixels, Box
Fighters, Bear, Bunny & Lizard, Battlehorn, Project Picket and Wisdom Orb each
have an address of their own. `/showcase` lists nine published pages and shows Box
Fighters alone. A maker from outside has no way in.

Other galleries list games made with AI. In ours the characters think while you
play, on computers that people share, and the page can say what kind of computer
did it.

## Goals

- `/showcase` becomes the front door for games and apps, at a level that stands
  beside the best stores, in the site's own style.
- A visitor plays within one press, on a phone too.
- Anyone can offer a game or an app that they host. Sev checks each one before it
  shows.
- Games that run on community computers stand first and say so.

## Outside this change

- Running other people's code on our servers. The data below leaves room for it.
- Accounts, email addresses, comments, likes, ratings and play counts.
- Taking payments. A paid game sells on its maker's own site, and its box says that
  it costs money.

## What would make it a failure

- A number, a maker or a "live" sign on the page that is made up.
- A stranger's code running on our site.
- A page that is lovely and slow.

## What Sev decided, 27 December 2026

- The page opens with the Living Desktop: Vancouver Pixels at night, the
  characters' house, and a line to the kind of computer that thinks.
- Under it the games stand as 1997 boxes on lit shelves.
- It holds games and apps, and the stories and guides of today.
- Anyone sends a link, and Sev approves it.
- All are welcome. A game need not use community computers.

## Approaches

| | What it means | Trade-off |
|---|---|---|
| **Grow `/showcase` (chosen)** | One page, one menu entry, the published pages keep their place | The page's code is written again |
| A new `/games` page beside it | The old page stays untouched | Two galleries, and a visitor has to know which |
| A site of its own | Free of the gateway's rules | A second thing to run, and the network's front door loses its games |

For what makers send:

| | What it means | Trade-off |
|---|---|---|
| Our games only | Fastest | A shelf, and no platform |
| **A link, checked by Sev (chosen)** | The maker hosts it, and Play opens their site | Sev's time for each entry |
| Uploads that we host | Every game plays in the page | Strangers' code on our servers needs a sandbox, limits and moderation of its own |

## The page

The joined mock-up holds the look: `docs/design/showcase/` has its shelves on a laptop
(`shelves-1440.webp`) and on a phone (`shelves-390.webp`), and the page of one box
(`box-page-1440.webp`). They are drawings from before the build: the values marked Sample,
the credits, and Add yours in them are left out of part one. The site's menu stays in the header and in the Start menu. In order:

1. **The Living Desktop.** Featured game, Play, Look inside. The house replays a
   moment recorded from the city, with its date, until part three makes it live.
2. **The shelves.** All, Games, Apps, Stories and guides. Entries on community
   computers stand first and carry a lit strip, "Play with community computers".
   Then the others, the newest first. Nine stories and guides have a cover of our
   own drawing and a line of their own; any other stands in cloth with its title.
3. **Add yours.** Three steps and an empty box. It arrived with part three below,
   since the pages promise only what is built.

Each game or app has its own page, `/showcase/NAME`, as the back of its box: Play,
what it is, how it was made, the kinds of computers that think, more boxes. A
link to it shows the box's picture when someone shares it, so the gateway writes
the title, the line and the picture's address into the page it sends.

Game pages show kinds of computers, such as "Mac, Apple M5", read from the boxes
that answered and dated. Another maker's page has no such list. The stories and
guides credit the boxes that made them by name, as they do today.

The home page keeps its Box Fighters card and its link to the showcase. (ADR 0079 gave it the shelf in place of the card.)

Shadows and gradients come into the showcase's own stylesheet. The site's style
sheet keeps its rule against them, and its test covers the new sheet with the
exception written down.

## How a game gets in

1. The maker opens Add yours with an ordinary Community Tokens key. A key is free
   and takes no vouch. The messenger's 24-hour keys are refused, because the maker
   needs the key again to see the answer. A box's owner key is refused too: it
   changes when the box's owner renews it. The page keeps the key in memory alone.
2. They give: game or app, a title (up to 60 characters), one line (up to 140), an
   `https` address, a cover picture, who made it, and if they wish how it was made
   (up to 2,000 characters). The entry's name in the address comes from the title.
   The maker may change it until it is approved, and then it stays. They tick that it is theirs to show and that it
   follows the Community Rules. They may say that it uses community computers.
3. The gateway puts it in the queue. The public sees none of it.
4. Sev opens the address, plays it, and approves it, declines it, or asks for a
   change with a reason.
5. The maker sees the state and the reason on the same page, with the same key.
6. A change to an approved entry waits in the queue too, and a second change takes
   the place of the first. The approved version stays on the shelf until then. The
   maker can take an entry down at once.

Sev works with commands, as with every other steward's act (ADR 0003 keeps
operator tokens off the web):

```
deploy/admin.sh showcase-queue
deploy/admin.sh showcase-picture REVISION > cover.png
deploy/admin.sh showcase-approve REVISION [--pool]
deploy/admin.sh showcase-ask REVISION "REASON"
deploy/admin.sh showcase-decline REVISION "REASON"
deploy/admin.sh showcase-decline-key LABEL "REASON"
deploy/admin.sh showcase-remove NAME
```

Every version sent has a REVISION of its own. An approval names the one Sev looked
at, so a version sent in the meantime cannot slip through.

`--pool` gives the lit strip. Sev gives it after seeing the game call community
computers, so the strip never rests on the maker's word alone. A new address drops
the strip until Sev gives it again.

## Safety

- **The gateway never opens the address.** It stores the text, and the visitor's
  browser follows it. An address with a login in it, a port, a bare IP address, more
  than 300 characters, a scheme other than `https`, or our own domain is refused.
- **A site can change after it was approved.** The page shows the site's name beside
  Play and says that it is another site. `docs/operations.md` gets a list to look
  over once a month.
- **Other people's games open in a new tab,** on their own site, with no referrer
  and no way back into our page. The button says that it leaves the site.
- **Only our own games play in the page.** Their addresses stay a list in the
  gateway's code, as ADR 0066 has it. Box Fighters is on it today.
- **Pictures.** PNG or JPEG, up to 2 MiB. The gateway reads the width and height
  first, decodes one picture at a time within a limit, turns it the right way up and
  writes a new file of a fixed size. A small picture stands on a soft copy of
  itself, and so does the cover of a book, a record, a film or a picture, which
  is shown whole (ADR 0088). The form makes a lighter copy of a heavier file. What it serves is its own picture and carries
  none of the original's hidden data. The page loads pictures from our site alone.
- **Text** shows as it was typed, HTML included. Control and direction characters
  come out, and the queue marks a title that mixes alphabets or has letters that
  the checks do not know.
- **Names.** Our own games' names and the words the routes use are reserved. A title
  or a maker's name that claims to be Community Tokens or the Foundation is refused.
  The name of an entry that was removed stays with its maker.
- **Limits.** Three waiting entries a key, ten sent a day a key, five waiting from
  one network address, 100 waiting in all and 500 live. Past that the page says so.
  Sev can decline all of one key's entries at once.
- **Rules.** The Community Rules cover entries. Each entry's page has a line for
  reporting it, to the address in the code of conduct, and `showcase-remove` takes
  an entry off at the next request.
- **Privacy.** The entry holds what the maker typed, the picture and the key's id.
  The network address is kept while the entry waits, for the limit above. The form
  says that a name typed under "made by" is public, that a copy of a removed entry
  stays in the backups for up to 407 days, and that whoever loses the key has to
  write to Sev. It asks for no email address.
- **Licences.** The page says that the makers' pictures belong to their makers.

## Data

A new table, `showcase_entries`, holds one row for each version sent: its revision,
the entry's name, its state (waiting, live, change asked, declined, removed), kind,
the fields above, the picture, the key's id, the strip, and the times of sending
and deciding. A declined or removed row loses its picture at once and its text
after 30 days.

A stored picture is at most 150 KB. At 500 live entries and 100 waiting ones that
is 90 MB. Each deploy keeps a copy of the database on the server's own disk, 20 in
all, so at the limit they take 1.8 GB of its 20.

Our own entries live in the repository with their art, so they are there on every
gateway and in every test.

Each gateway has its own database, and a key works on one gateway. Makers send to
the hub. A setting of `ct-gateway serve` says which gateway takes entries. The
others refuse them and link to the hub's shelf.

`GET /api/showcase` keeps its shape for the published pages. New routes:

| Route | For |
|---|---|
| `GET /showcase/{name}` | an entry's page |
| `GET /api/showcase/entries` | the live entries |
| `GET /api/showcase/entries/{name}/cover` | a picture, with an address that changes with it, so browsers may keep it |
| `GET /api/showcase/mine` | a key's own entries and their states |
| `POST /api/showcase/entries` | send one, as JSON with the picture inside, up to 3 MiB |
| `PUT` and `DELETE /api/showcase/entries/{name}` | change it, take it down |

## Speed

The first screen loads under 1.5 MB on a laptop and under 700 KB on a phone, and
the rest as the visitor scrolls. The fonts, styles and scripts take about 370 KB of
that today, so the phone gets a smaller picture of the city. Motion stops when it is
out of sight, has a Pause button, and stays off for people who asked for less.

## Parts

Each part is a pull request that Sev merges, and the site works after each.

1. **The new page with our own games.** The look, the shelves, the box pages, the
   pictures for shared links, today's stories and guides.
2. **The queue.** The table, the checks, the routes and the commands. Visitors see no
   change.
3. **Add yours.** The form, a maker's own list, and other makers' boxes on the shelf.
   Built. The opening, the taskbar and the empty box "Create living worlds" lead to the form,
   which stands after "Next door". Makers' boxes follow ours, 48 to a page, and each has
   a page of its own. The hub's unit passes `--showcase-entries`, and `deploy.sh` takes it
   out for every other gateway, whose page links to the hub's form.
4. **Alive.** The house shows what the city does now. This needs a small change in the
   city's own repository.
5. **More games play in the page.** One small change for each game.

ADR 0076 is promised to #269, so the decision record here is 0077. It amends 0066.

## Tests

- Each rule under Safety has a test that fails when the rule is broken.
- Browser tests at 320 to 1920 px: Play on the first screen, the shelves' order, the
  filters, the keyboard, reduced motion, and the sizes under Speed.
- The queue from end to end: sent, invisible, approved, on the shelf, changed, the
  old version still there, removed.
- `docs/operations.md` gains the steps for the queue.

## Left to the builder

The drawing code, file formats, the exact motion, and how the boxes tilt.

## Settled by Sev, later on 27 December 2026

1. The new covers and poses are approved.
2. The Community Rules guide what is refused. Paid games are welcome, and the maker
   says when a game costs money.
3. The people who made a game get the credit for it, by name:

   | Game | Credit |
   |---|---|
   | Vancouver Pixels, Solnechnogorsk Pixels, Bear, Bunny & Lizard | Sev Geraskin and April Ai |
   | Box Fighters, Project Picket, Battlehorn, Wisdom Orb | Sev Geraskin |

4. Solnechnogorsk Pixels is a game of its own, with its own box.
