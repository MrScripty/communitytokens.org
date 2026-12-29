# 0082. Every page stands in one frame

## Status

Proposed. It amends ADR 0077: shadows and gradients are for every page in the frame, and the
pause of motion is kept for all of them. It amends ADR 0079: on the landing page too a window
that fills the screen leaves the taskbar in sight. The other pages of the site move into the
frame one by one, each on a branch of its own, and go live together in one pull request.

## Context

The Showcase (ADR 0077) and the landing page (ADR 0079) have a look of their own: a city at night,
grey windows on lit walls, a taskbar with a Start menu, a street at the foot. The dashboard, the
badges, the leaderboard, the heroes, BrowserNode.exe, Support and Security keep the flat windows of
`style.css`, each with its own copy of the head, the menu and the footer, and the menus differ from
page to page. Sev approved drawings of all of them in the new look on 28 December 2026 and wants it
soon, so several people build pages at the same time.

The two looks had grown apart in their files as well. The parts that the Showcase and the landing
page share stood in `showcase.css` among the shelves, and each page wrote its own taskbar. In a
window that filled the screen the taskbar was out of reach, and the Showcase put a second bar over
its first one for a window that somebody closed.

## Decision

- **One frame writes every page.** `web/frame.html` has the head of the document, the head of the
  page, the Start menu, the street, the footer and the taskbar. A page says what it is in a `Frame`
  (`web/frame.go`): its path, title and line, its sheets and scripts, the parts in the taskbar, the
  wall behind it and who stands on the street. Its own file holds `<main>` and whatever stands
  beside it. A page that stays the same hands both to `stand` in a file of its own, such as
  `web/security.go`, and the site's handler adds the tags of the preview (ADR 0080). The landing
  page and the shelves, which the gateway writes for each request, use the same `Frame`.
  A page may name scripts that run ahead of its sheets, as the landing page does to take an invite
  out of the address (ADR 0086).
- **The places are one list.** The head has seven of them, without the page one is on, and
  behind a groove the two for giving and for help (ADR 0089) on every page. Those two stay in sight
  where the others fold. Beside all the links the name of the page stands under that of the site. The
  Start menu has all fourteen, each with its picture, and marks the page.
- **A window's own size waits.** A page may give a window a margin, a width or a height; the frame
  sets them aside while the window fills the screen.
- **`frame.css` draws what pages share,** and each page adds one sheet of its own. A class in it
  means one thing everywhere: the entries' `.floor` and `.facts` have become `.planks` and
  `.traits`, and the Showcase's `.led` has become `.hub`. `frame.js` has the behaviour: the pause,
  the tabs, the clock, the count of computers and which part is in front.
- **Shadows and gradients are for every page in the frame.** `style.css` still has neither, and it
  goes when the last page has left it. `TestShowcaseSheets` finds the new sheets by itself and holds
  them to the other rules: motion only for visitors who take it, and files from this site alone.
- **Text is 16 px or more, and 20 px on a screen from 1920 px on.** The sheet sets the root once,
  and sizes are in rem. The Showcase keeps 16 px there for now.
- **On a phone the Donate image leaves the head,** and Support Public AI in the Start menu leads there. The
  landing page still has the image in its head between 375 and 700 px.
- **The operator's line stands in the footer.** The head has the name of the page in its place. The
  licences, the line on receipts, what a token is, our official accounts, the credits for the map data and the
  Foundation's logo are on every page, and the partners (ADR 0027) on the landing page alone.
- **Windows live beside the taskbar.** A window that fills the screen ends above it. Start, the menu
  and the parts work, a part of that window scrolls inside it, and a link to any other part restores
  the page first. Escape closes an open menu before it restores the window. A closed window comes
  back from the taskbar, from its place there or from a button that stays as long as it is closed. A
  rolled-up window still stands on the page and has no button. A page without the frame has the bar
  of minimized and closed windows as before.
- **The pause of all motion is one setting for all these pages,** under the name it had
  (`ct.showcase.paused.v1`), so whoever paused the Showcase finds them still. The security page says
  so in words that hold while pages move over.
- **A page is found by its frame.** The tests take the framed pages from the site itself and check
  each one: ids, headings, links of the taskbar, widths from 320 to 2560 px, contrast, weight, windows,
  the menu, the pause, and an owner's status in the head. `web/pages_test.go` has what the tests know of each
  page in lines of its own, and `web/web.go` embeds each page on a line of its own, so work on two
  pages meets in no line.
- **Security is the first page to move.** Its words are the ones it had, less the colon after each
  bold lead that has become a heading, and with a new sentence on the pause.
- **On Support a computer has as much room as money.** Two halves of one size stand side by side, each
  with its billboard, its window and its big button, and the lime button of the page is the one that
  begins sharing. Time has a window of its own, with three ways to begin. One line tells whoever looks
  for help where to write.

## Consequences

- A change to the head, the menu or the footer is one edit, and shows on every page in the frame. A
  fault in it does too.
- Until the last page has moved the site has two looks, and `style.css` stays.
- The Showcase and the landing page keep the eleven places of the Start menu that people know (`ShortMenu`),
  with the pictures and the lines of the whole menu since ADR 0094, and `showcase.css` sets back a few values of
  the frame for them. Both go with the last page.
- The messenger is served on box addresses as well, from its own folder. It takes the frame's sheet
  under an address of its own when it moves.
- `TestContrast` reads `style.css` alone. For a page in the frame the browser test measures the words
  against the pixels behind them, and it runs by hand.
- A page in the frame downloads `frame.css` whole, tables and fields too: about 10 KB packed.

## Options turned down

- **A script that writes the frame,** as in the drawings. Without a script, and for the sites that
  read previews, the page would be empty.
- **Two sheets, one for the frame and one for what stands in windows.** Each page needs both, and a
  builder would have to know which one has a rule.
- **All pages built on one branch.** The work could not be shared out, and nobody could review it. Each page has a
  branch and a review of its own, and the branches meet on `feat/shared-frame`: Sev wants one look on the whole
  site on the same day.
- **A length for the chains of every sign,** or a script that measures them, as in the drawings. The
  chains are longer than any band is high, and the ceiling cuts them.
