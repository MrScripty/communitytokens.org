# 0094. The interface is one set of parts after Windows 98

## Status

Proposed. It amends ADR 0082: each place in the Start menu has its picture, and etched lines stand between the groups.

## Context

People who saw the new look asked that the first site's character stay: classic title bars, bevelled grey
buttons and window frames, a Start menu, familiar controls. They put it as one community with two design
layers. Sev asked on 28 December 2026 for "the right classes to make sure that we have Windows boxes and
places", with the present design kept, and for a change to stay only when it looks better than what it replaces.

The parts had come apart. A window had one tone to a side, fields had three different edges, a tick was the
browser's own, some title bars had a picture and others none, and three grey buttons had a lime foot. Sev took
that foot for a fault: "it's like a bleed over. I think it should only be for the games."

Twelve changes were drawn, and three judges compared pictures of the old and the new page without knowing which
was which, at 390 and at 1440 px. The judges passed the controls: they saw no difference between identical
pictures, turned down a page spoiled on purpose, and chose the same design when the sides were swapped. A change
stayed when most judges preferred it, its marks for beauty were higher and its marks for clearness no lower, for
each screen by itself.

## Decision

**Two layers.** The interface is what one works with: frames, title bars, buttons, fields, status bars, the
taskbar and the Start menu. `frame.css` draws it, and it looks the same on every page. The environment is what
one looks at: the city, the brick, the rooms, the shelves, the boxes, the signs and the lime wires. Each page has
its own.

**The parts of the interface:**

| Part | Drawn as |
|---|---|
| Window (`.win`, `.window`) | grey `#c0c0c0`, a raised edge of four tones: white and `#dfdfdf` where the light falls, `#808080` and `#0a0a0a` where it does not |
| Title bar (`.bar`, `.titlebar`) | from `#000080` at the left to `#1084d0` 48 px past the right end, and white words read at 4.5:1 up to nine tenths of the way; the picture of the window first, the one that its button in the taskbar has |
| Button (`.btn`) | the raised edge. Pressed, the edge is turned round and the label goes down and right by one pixel, while the button keeps its place |
| Main choice (`.btn.default`) | a black line of one pixel around the button |
| Biggest step (`.btn.go`) | lime, with the same edge in greens and the same black line; one in sight for each window. On the dashboard it is Chat on the card in view, while its computer answers (ADR 0084) |
| Keyboard's place | dots inside the button, and the ring of black and lime around it |
| Disabled button | the label etched: grey with a white edge |
| Field, tick, notice | white in a sunken edge of four tones; a tick is black, in a square of 26 px, and a choice of one is a dot in a circle of the same size |
| Well (`.well`) | a map, a drawing or a figure in the same sunken edge |
| Taskbar | from 701 px on, the part one is on is held down, on a weave of white and grey |
| Status bar | from 701 px on, sunken fields at the foot of the network map and of Recent Activity |
| Group box (`.groupbox`) | from 701 px on, a step of a form in an etched line with its name on it |
| Start menu | a picture for each place, etched lines between the groups, a band in two blues at the side |

**The lime foot and the lime light under a thing belong to the boxes on the shelf.** `.btn.lit` is gone.

**On a phone every button is 44 px high or more.** The three small buttons of a title bar keep their size, and
so do links in a sentence.

**A page sizes the parts and leaves their edges alone.** `TestWindowsParts` holds the sheets of the pages to
that, and to the frame's colours for whatever lies sunken on them, and `TestWindowsPartsMeasures` measures the parts on every page in the frame, in a browser.

The measures of the edges were read from 98.css by Jordan Scales (MIT). The rules and the pictures of the edges
are our own.

## Consequences

- A page that moves into the frame takes its parts by their classes, and a change to a part is one edit.
- The steward's desk (ADR 0090) stands outside the frame and takes the same parts from `frame.css`, which its host serves too.
- An edge is a small picture, so a page asks for up to eight more files, of less than 500 bytes each. Until they
  arrive, and where a browser refuses them, the border shows the same light and shade in two tones.
- Title bars and buttons that grew to 44 px move what stands below them on a phone by a few pixels.
- In the visitor's own colours a tick is the browser's, and the focus is a solid line.

## Options turned down

These lost the comparison, on both screens unless a screen is named:

- **A blue map with stars,** as on the first site. The judges found it louder, and its offline names harder to read.
- **A grey frame around the first words of the page.** It crowded them.
- **Tabs in one grey without the green strip.** All three preferred their look, and found the chosen tab less clear.
- **On a phone: the status bar, the group box and the woven button of the taskbar.** The first two took room that
  the words need, and the third made its word a little harder to read.

These were left out before the comparison:

- **+, - and home under the map of the landing page.** That map stands still (ADR 0071), so they would do nothing.
- **Grey title bars for windows that wait.** They take away blue, which people asked to keep.
