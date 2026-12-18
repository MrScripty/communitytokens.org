# 0027. Partner logos sit outside the artwork licence and are served from the site, scaled from their owners' files

## Status

Proposed

## Context

- Sev, 17 December 2026: "It's in partnerships with BCAI and we want to put
  their logo there as well", on the landing page, from the BC + AI press kit.
- BC + AI lists the partnership on its own site. Its partners page
  (<https://bc-ai.ca/about/partners>, read 17 December 2026) shows the Economy
  of Wisdom Foundation under "Community", and CommunityTokens.org as a
  "Foundation project": "An initiative of the Economy of Wisdom Foundation."
  The press kit's "Community partners" list names the Economy of Wisdom
  Foundation too.
- The press kit (<https://bc-ai.ca/press-kit>, read 17 December 2026) offers
  two logo files, v1.0 of 6 November 2026: colour (mint letters and a lime plus
  on navy) and white on black. Both are 886 × 886 JPEGs on an opaque dark
  square, and each carries the rights note "Approved brand asset". The press
  kit offers no vector or transparent file, and says a logo on a light page
  shows as a dark tile. Its downloads section opens: "Download BC + AI logo
  graphics, the default social card, site and app icons, and the cleared
  photographs for media and partner use."
- BC + AI's terms (<https://bc-ai.ca/terms>, last updated 2 July 2026),
  section 4: "Unless otherwise noted, site content is owned by BC + AI or used
  with permission. You may reference and share public materials with
  attribution, but may not reproduce or commercialize content without
  permission." This record reads the press kit's downloads line as the note
  that lets a partner show the logo, with attribution. A written approval from
  BC + AI, if Sev holds one, belongs here with its date.
- The press kit's naming rule: "Use the canonical name on first reference. Use
  BC + AI after that. Keep spaces around the plus sign." The canonical name is
  BC + AI Ecosystem Association.
- The design guidelines (<https://bc-ai.ca/design-guidelines>) name the
  typeset wordmark as BC + AI's mark, and call the press kit's colour file "the
  original colour BC + AI ecosystem graphic". Their wordmark rules forbid
  recolouring, rotating, outlining, condensing or adding effects, ask for clear
  space of the B's cap height on every side, and say: "Do not set the wordmark
  below its 14px chrome size." This record applies those rules to the graphic
  as the stricter reading. The guidelines retire the DNA-helix square: "It is
  not current, and it must not be reproduced in new work."
- ADR 0015 puts the Foundation's original artwork under CC BY-NC-ND 4.0. The
  folder list in `LICENSE-ARTWORK` takes in every logo under `web/img/`, which
  would sweep in a partner's mark. The Foundation cannot license another
  organization's mark.
- The site loads every resource from itself. The gateway's CSP sets
  `img-src 'self' data: blob:`, and `TestNoThirdPartyRequests` fails a page
  that loads from another host. `web/web.go` serves PNG and WebP images and
  maps no JPEG type.

## Decision

- ADR 0015 stands. This record narrows the folder list in `LICENSE-ARTWORK` to
  the original artwork 0015 names: partner logos live in `web/img/partners/`,
  and `LICENSE-ARTWORK` leaves that folder out of CC BY-NC-ND 4.0 and names
  each logo's owner and source. The README and CONTRIBUTING licence lists say
  the same.
- A partner logo is its owner's file, scaled and converted, with no
  recolouring, cropping, outline or effect. The BC + AI logo is the press
  kit's colour file, `bcai-presskit-ecosystem-logo-colour-v1.0-20261106.jpg`,
  whose SHA-256 is
  `385fe04fd683be190e2637aa82699bcf132884c568ac5b1a4c5935299b37b498`, as the
  press kit lists it. ImageMagick 7.1.1-47 and cwebp 1.6.0 made the two
  files:

  ```sh
  magick bcai-presskit-ecosystem-logo-colour-v1.0-20261106.jpg -strip -filter Lanczos -resize 180x180 \
    -define png:exclude-chunks=date,time,tIME PNG24:web/img/partners/bcai-logo.png
  cwebp -quiet -lossless -z 9 -metadata none web/img/partners/bcai-logo.png -o web/img/partners/bcai-logo.webp
  ```

  `-strip` and `-metadata none` drop the JPEG's metadata: the creator's
  byline, the title, and the IDs of the design tool's document and user.
  `LICENSE-ARTWORK` names the owner and the source in their place.
- The landing page's footer shows the logo after the Foundation's, at the
  same 4.5 rem, with a 1 rem gap between them for clear space. The site draws
  its pixel art with `image-rendering: pixelated`; the partner logo takes
  `image-rendering: auto`, so the browser scales its set type smoothly. At
  4.5 rem the letters stand about 16 px tall, the cap height of type set near
  23 px, above the 14 px chrome size.
- The line beside the logo reads "In partnership with the BC + AI Ecosystem
  Association", linked to <https://bc-ai.ca/>, with "BC + AI" kept on one
  line. The line after the licences reads "Partner logos belong to their
  owners", so a reader of the page sees that CC BY-NC-ND 4.0 leaves the logo
  out. The logo has alt text and, like the Foundation's, no link of its own.
- `TestPartnerLogo` in `web/partners_test.go` checks the footer's markup, the
  files' types and sizes, the SHA-256 of both files, three of the press kit's
  colours in the PNG, and the CSS rules. `TestOpenSourceCommunityFiles` checks
  the exception in `LICENSE-ARTWORK`, the README and CONTRIBUTING.

## Consequences

- `LICENSE-ARTWORK` and the footer show a reader which files belong to others.
- A new version of the BC + AI logo means fetching the file, checking its
  hash against the press kit, running the two commands again and updating the
  two hashes in `TestPartnerLogo`. A swapped or recoloured file fails the
  test.
- On the site's grey windows the logo shows as a navy square, as the press
  kit describes.
- The gateway binary grows by 26 KB, and `web/web.go` embeds one more folder.
- The logo shows on the landing page alone. The other pages' footers stay as
  they were.
- A fork of the code has no right to BC + AI's logo or the partnership line.
  It deletes `web/img/partners/`, the two `img/partners` patterns in
  `web/web.go` (a `go:embed` pattern that matches no file fails the build)
  and the footer's partner markup.

## Options turned down

- Loading the logo from bc-ai.ca: the CSP refuses it, and each visit would
  reach BC + AI's server.
- Serving the 886 px JPEG as it stands: 59 KB for a 72 px picture, and a new
  content type in `web/web.go`.
- The white-on-black file: the colour file is the press kit's first logo, and
  its navy sits with the site's navy.
- The press kit's 180 px app icon: it is already a 180 px PNG, and it carries
  the DNA helix the design guidelines retire.
- The name as text alone: Sev asked for the logo.
