# 0080. Every page has a preview of its own

## Status

Proposed. It extends ADR 0077, which gave the pages of our games a title, a line and a picture
for shared links. Amended by ADR 0088: a title and a line begin with what the visitor can do.

## Context

Sev, 28 December 2026: "can we make sure that the preview comes out also excellent and meaningful
for every page rather than just generic same icon? Meaning when I paste a link to WhatsApp or other
application, the preview comes out, ooh, I want to take a look at that as well in the style." LinkedIn
was named as well.

Apps that show a link read Open Graph tags from the page's head. They run no script, read the first
part of the page alone, and take whole addresses. WhatsApp shows no picture of more than about
300 KB, and may cut a square from the middle. The home page, the showcase, the dashboard, the
messenger and seven more had no such tags. They are files compiled into the gateway, and each gateway
serves them under an address of its own (ADR 0062).

## Decision

- **One table holds every preview.** `web/preview.go` has the title, the line, the picture and its
  description for each page. `TestEveryPageHasAPreview` fails for a page that the table lacks.
- **The gateway writes the tags as it serves the page,** below the title and within the first 4 KB:
  Open Graph's type, site name, title, description, address, picture with its type, size and
  description, and locale, and the large card of X. The addresses start with the gateway's own, so a
  link to Frankfurt shows Frankfurt. The page's ETag covers the tags.
- **The address of a picture holds its version,** a hash of the file. Facebook and others keep a picture by
  its address, so a picture drawn anew shows as soon as an app reads the page again.
- **A page packed with gzip goes out plain to whoever asks for a part of it.** Slack and Facebook read the
  first part alone, and a piece of a packed page may not open.
- **The site's handlers learn the address from the request.** `web.At` puts it there, and `web.As` adds a
  preview that takes the place of the table's. `web.PreviewTags` gives the same tags to a page that is
  a template of its own.
- **Each page has a picture of its own,** 1200 by 630 and under 300 KB, drawn from the site's art by
  `tools/art/page_previews.py`. What matters stands in the middle square, and the words read at 300
  pixels wide.
- **A picture in the repository holds no figure that changes,** and none that is made up. The podium of the
  leaderboard has places and no names, and the screens of the control room have no numbers.
- **A box's own address says whose it is.** The page at `<box>.communitytokens.org` is the messenger. Its
  preview has the messenger's picture, and the box's name from that address in the title and the line.
  A disabled box shows nothing further, as before.
- **A page without an entry shows the picture of the site.** `any-page.png` is for a page that slips
  past the test, so a link to it never comes out bare.

## Consequences

- A new page takes two or three sentences and a scene. `tools/art/README.md` says how.
- Apps keep a preview for days. A corrected picture or word reaches a link that was shared before when
  the app reads the page again; LinkedIn's Post Inspector asks for that at once.
- The gateway writes about 900 bytes into each page it serves, and works out the ETag at each request.
- The pictures add about 400 KB to the program.
