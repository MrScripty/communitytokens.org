# 0101. A creation opens with a premiere

## Status

Proposed

## Context

A maker's creation that the steward puts in front stands on the Showcase as the others do, a little ahead. Sev wants
each of them to get an opening in the spirit of an old movie theatre, without anybody making an animation for it
([issue #481](https://github.com/economyofwisdom/communitytokens.org/issues/481)). The landing page has to stay as fast
as it is.

## Decision

- **A premiere is a page of its own,** `/showcase/NAME/premiere`. `web.PremierePage` writes it from what the maker sent.
  A shared link has one preview for each address, and here it is the premiere's own picture
  (`internal/preview/premiere.go`).
- **It is a cinema on the street of the landing page.** The figures walk past, the board lights up with the title and
  the maker, the doors open, and the maker's cover stands on a stage between two curtains. That takes five seconds.
- **The page is written as it looks at the end.** `premiere.js` runs in the head and sets the class `play` before the
  first paint, and the style sheet moves everything by that class. So the page is whole without a script, with reduced
  motion and for whoever paused motion on the site.
- **It plays on each visit.** Skip stands in the head from the first moment, and Escape and the keyboard's focus on a
  button end it too. The opening ends with its own animation, so a tab opened in the background plays once
  somebody looks at it.
- **Each of the nine kinds has its words and its sign.** `Kind.Billed` says "A game by", and `tools/art/premiere.py`
  draws the sign that the parade carries.
- **The page says what the maker sent.** What the maker left out leaves no line. The button names the site that it opens,
  and says when the creation costs money.

## Consequences

- The landing page, the shelves and the page of an entry load no file of the premiere.
- The page, its style and its script weigh 13 KB packed, and its own art 7 KB. The rest is on the site already, and
  the city picture is the largest part of it.
- The footer is a template of its own in `frame.html`, since this page has a street of its own and still owes the
  licences and the credits of the map.
- A title or a maker in letters that the pixel font lacks, such as Chinese ones, stands on the page in a font of the
  visitor's. On the picture of a shared link the entry's name stands in for such a title, and the kind stands alone
  for such a maker, as ADR 0081 has it for the other pictures.

## Options turned down

- **The opening on the entry's page.** That page would carry the cinema for good, each visit there would begin with it,
  and one address has one preview.
- **Starting the opening at the end of the page.** The last picture would flash up before the first one.
- **An end by a timer.** It would run out in a background tab before anybody had seen anything.
