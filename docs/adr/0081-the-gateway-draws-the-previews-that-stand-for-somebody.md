# 0081. The gateway draws the previews that stand for somebody

## Status

Proposed. It extends ADR 0080, which gives every other page a picture drawn ahead, and changes the
preview of a maker's entry that ADR 0078 set.

## Context

Sev asked on 28 December 2026 for a preview worth opening on every page. Two kinds of page stand for
somebody: the Hero Profile of a box, `/hero/<box>`, and the page of a game or an app that a maker sent,
`/showcase/<name>`. A link to a Hero Profile showed no picture. A maker's entry showed its portrait
cover as a small card. The gateway learns their names, badges and covers while it runs, so no picture
of them can be drawn ahead.

WhatsApp and LinkedIn keep a picture by its address. The server has 2 GiB of memory for everything.

## Decision

- **`internal/preview` draws in Go,** 1200 by 630, on scenes that `tools/art/previews.py` makes from the
  site's art. The site's own fonts and badges come from package `web`.
- **A Hero Profile shows** the box's display name, "Hero of the community network", its declared place,
  up to six badges in the order the site ranks them, and a smiling computer. Whether the box is online
  and what it counted stay out, since a site keeps the picture for days.
- **A maker's entry shows** its box on the lit shelf, as our own games have, with its title and line. It
  wears the lime strip only when the steward gave it.
- **Names are other people's words.** The site's letters write Latin, Greek and Cyrillic. Emoji are left
  out of the picture. A name with a letter that the fonts lack, such as a Chinese or an Arabic one, is
  shown as the box's or the entry's name of a to z, digits and hyphens. The page's title and the tags
  keep the name as it was typed.
- **The address of a picture holds its version,** a hash of what is drawn: a new name, place or badge
  gives a new address. At that address a site may keep the picture for a day. An older address shows the
  picture as it is now.
- **One at a time, on the press of the covers,** and the last 10 MiB of finished pictures stay in memory:
  over a hundred Hero Profiles. Requests for one picture share its drawing. Up to eight different
  pictures wait for the press, and further ones get 503 at once, so that a maker who sends a cover still
  has a turn. Whoever waits more than 5 seconds gets 503 too, and may ask again.
- **A box that is unknown, released or disabled, and a test box, has no picture** (404). Its page keeps the
  preview of all Hero Profiles.
- **`golang.org/x/image` and `golang.org/x/text` join `go.mod`.** The first reads the fonts and scales the
  covers. The second joins accents to their letters and turns letters of another width or style into
  plain ones. `golang.org/x/sync`, which SQLite's driver brought already, is now named for its
  `singleflight`. All three are kept by the Go project.

## Consequences

- A drawing takes up to 20 MiB and, on an M4 Pro, 20 to 50 ms.
- A change to how pictures look raises `preview.Look`, or the sites go on showing the old ones.
- A picture that a site kept outlives a box that left the network. The gateway cannot take it back.
- The scenes add about 80 KB to the program.
