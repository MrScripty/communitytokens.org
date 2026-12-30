# 0088. The Showcase takes every kind of creative work

## Status

Proposed. It amends ADR 0077 (what stands on the shelves, the tabs, and the words of the sign and the
strip), ADR 0078 (what a maker sends, and how somebody without a key gets one), ADR 0079 (the sign over
the landing page's shelf) and ADR 0080 (how a preview begins).
Amended by ADR 0090: on the shelf a cover fills the front and loses up to 6% of a side there. A picture in
a frame shows whole.

## Context

Sev, 28 December 2026: "make sure it's not just games on a showcase, but it's games, apps, books,
and creative media." The form asked for "a game" or "an app". An author who came with a book, a
website and no app met words for games at each step, had to leave the form for a key, and would have
stood on the shelf as a game box with Play on it.

Of the short texts that people meet first, such as the preview of a shared link, Sev said the same day:
"it says home computers play games, but also give a chance to the audience to play. You can play or watch
home computers. Like, what's in it for the user?" And to makers: "Create living worlds."

The database refuses any other kind: `showcase_entries.kind` has a CHECK that takes `game` and `app`
alone. A rollback brings back a gateway that knows these two words.

## Decision

- **Nine categories, one word each:** `game`, `app`, `book`, `blog`, `music`, `film`, `art`,
  `interactive`, `other`. `web/kinds.go` is the one table of them. It has the words of the form, the
  verb on the button, the strip, the shelf and the object that stands there.
- **Five tabs:** Everything, Games, Apps, Books (books and blogs) and Creative media (the rest).
  The stories and guides that volunteers publish stand under Books, behind the makers' books.
  `/showcase#stories` and `?show=stories` go on leading there. The gateway counts the entries, and
  the page adds the stories once it has read them. A tab has no number while either is unknown.
- **The category comes first, and the form follows it.** None is chosen at the start. Labels, hints,
  the empty cover and the button take the words of the one that the maker presses. What was typed
  stays when they press another.
- **Two more links, where a category has a use for them:**

  | Category | Trailer | Shop |
  |---|---|---|
  | Game, interactive experience | Watch the trailer | |
  | Book | Watch the trailer | Buy or read |
  | Music | Watch the video | Buy or stream |
  | Film | Watch the trailer | Buy or rent |
  | Artwork | | Buy it or a print |
  | Another creative project | Watch the video | Buy it |

  They pass the checks of the main link and stand on the entry's own page, each with the name of the
  site that it opens. An app and a blog have none, and the gateway refuses one there.
- **The strip has words for each category,** and the steward gives it by the same rule, after seeing
  the calls (ADR 0078). On a game it says "Play with" community computers, an app and an interactive
  experience "Thinks on" them, a book or a blog is "Written with" them, and the rest "Made with"
  them. For a finished work the steward looks for the calls in the ledger, by the label of the
  maker's key.
- **The form makes the key.** An ordinary key stays the maker's identity, for the reasons of ADR 0078.
  Whoever has none presses "Make me a key" in the third step, accepts the landing page's notice and
  gets one from `POST /api/keys`, under its limits. The key goes into its field. The page offers to
  save it as a file, there and once more after the entry was sent, and forgets it when the visitor
  leaves.
- **A second column for the category.** `showcase_entries` gains `category`, `trailer` and `shop`.
  `category` has the word. `kind` has the nearer of the two words that an older gateway knows, which
  is `app` for all that is no game. A row of an older gateway has an empty `category`, and its `kind`
  counts.
- **A word that this gateway has never heard** counts as another creative project. The queue marks it.
- **A book stands as a book,** with pages and a cloth back, a film as a tape in its case, music as a
  record that looks out of its sleeve, and a picture in a gold frame. They are the box of ADR 0077
  with other faces, drawn in `showcase.css`. The rest stand as boxes.
- **A cover is shown whole on all that is no box.** A book for print is 1 by 1.6, a record is square and a
  painting may be wide, and cutting them to 3 by 4 took their edges off. The gateway scales such a picture
  until all of it stands on the front, with a soft copy of itself behind it. One that would lose at most one
  part in 30 fills the front. The picture of a box still fills its front and loses what stands over.
- **The form takes any picture that the browser opens.** One over 2 MB or 24 megapixels, and one that is no
  PNG or JPEG, goes out as a lighter JPEG that the browser makes. The gateway's own limits stay (ADR 0078).
- **A short text begins with what the visitor can do,** and then says who does the thinking.
  `TestPreviewsInvite` and `TestEntriesInvite` hold the previews and the lines of our own entries to
  it. A shared link to the Showcase names all four: games, apps, books and creative media. Three of our games are for watching: Vancouver Pixels, Solnechnogorsk Pixels and Bear, Bunny &
  Lizard. Their button says Watch and their strip "Watch community computers play". In the others the
  visitor takes part, so the button says Play. A game's page names "Your part" first among its facts.
- **The sign says Showcase, and under it Games, apps, books and creative media,** on the landing page and
  over the shelves. The landing page's own shelf holds games and apps, so the window under the sign says
  "Pick one to play or watch", and its button leads to the whole Showcase "with books and creative media".
- **The empty box calls makers with "Create living worlds",** and says how: send us the link.

## Consequences

- After a rollback the older gateway shows a book as an app: "App by", and Open on the button. Its
  links work, and the right words come back with the next deploy. A version that its maker changes
  meanwhile is an app until they choose the category again.
- The API's `kind` may have nine values where it had two. Rows from before have the word they had.
  `trailer` and `shop` are in an answer when the entry has them.
- `showcase-queue` prints the two links, so the steward opens up to three addresses for an entry. The
  monthly look at the live addresses lists them too.
- A new category takes a row in `web/kinds.go`, an icon and, if it is no box, its faces. The database
  needs no change.
- The form is longer: the window takes 960 px at 1440, where it took 740.
- The picture of a shared link has pages on top for a book, and shows the rest as boxes. Its strip has the
  words of the category.
- A cover sent before this decision stays as it was cut until its maker sends a new one.
- The words are drawn into the pictures of our entries too, so a new line or verb takes a run of
  `tools/art/entry_words.py`.

## Options turned down

- **A sign with the kinds alone, in two equal lines.** It read well, and the shop lost its name.
- **A wider CHECK on `kind`.** SQLite changes a CHECK by writing the table anew, with up to 90 MB of
  pictures in it, and an older gateway would show a book as a game with Play on it.
- **A page of its own for each category.** Five shelves of which most are empty make a poor shop.
- **Sending without a key.** The key is how a maker reads the answer and takes an entry down, and the
  site holds no email address (ADR 0078).
- **Higher limits for the picture at the gateway.** It decodes one at a time within 400 MB, and the front
  has room for 720 by 960 pixels, so more bytes would show nothing more.
- **What was typed kept in the browser.** A form that nobody has to leave needs no storage.
- **A strip for the maker's word.** ADR 0078 gives the reason.
