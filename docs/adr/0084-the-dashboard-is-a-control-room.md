# 0084. The dashboard is a control room

## Status

Proposed. It amends ADR 0060 (the map's window and its colours), ADR 0070 (where People online
stands), ADR 0075 (where the home page's link to Recent Activity leads) and ADR 0079 (the computers on
the dashboard's map have faces too).

## Context

The dashboard is the tool people work with: owners look whether their box is up, callers copy an
address, and it stands on a projector when a room joins. It had fourteen windows on a flat page, each
as important as the next, and lists that dropped what their window could not show. The other pages
move into the frame of ADR 0082, and Sev approved a drawing of this one on 28 December 2026: a tower
with its wall taken off, seen at night.

A new look must cost the tool nothing: each figure, address, message and key press that worked before
has to work after, and none of them slower or further away.

## Decision

- **Four floors, and four places in the taskbar.** The control room has the figures and the live
  windows, with the city behind its glass. Below it stand the computers, then the lines to other
  gateways, then the books. The taskbar's Overview, Boxes, Gateways and Ledger lead there, and each
  brings its window back when somebody closed it.
- **The live windows fill the first screen** from 1301 px on: the sign, the figures, the map, the
  console, the throughput and the lists end above the taskbar at 1440 by 900, 1512 by 860 and 1920
  by 1080. On a low screen they keep a least height and the page scrolls.
- **Nine windows in place of fourteen.** Recent Activity is a tab of Live Console. Compute Load, Top
  boxes and People online are tabs of Boxes and people. The two tables of the ledger are tabs too, so
  the newest call is one press away. Powered by People has left its window: the four stand on the
  control desk, and the bubble stands over the one who speaks.
- **A window keeps its title when its tab changes.** Its three buttons and its place in the taskbar
  carry that title (ADR 0082). A part behind a tab is a section with a heading of its own, for whoever
  hears the page.
- **Every address goes on working.** A part keeps the id that its window had. An address such as
  `/dashboard#activity-window` opens the tab, and the window if it was closed. A box's address leads to its
  card as before, and gives way to a section of the page alone, so a box that is called like some
  small element is still found.
- **A list scrolls in its window** in place of dropping its last lines, takes the focus so that arrows
  move it, and Recent Activity holds twenty events.
- **A refresh leaves alone what somebody holds.** Each row of a list and each card of a gateway or a browser
  tab is made once and rewritten where it stands. The focus, a selection and the scroll stay.
- **The sign over the figures says how old they are.** Waiting, live and out of date each have a mark
  and words. While the figures may be out of date the sign is amber, and the figures lose their lime.
- **A long figure takes room from its neighbours,** and when a row has no more room the figures of all
  time stand under the others. On a laptop of 1440 px the figures of 28 December 2026 fit one row, with
  room for a billion tokens. Narrower screens give the figures of all time a low row of their own.
- **A card names the GPU first.** Most calls run on it, and it stood nowhere on the card. A Mac names its
  chip once, and what nvidia-smi said in place of a GPU is left out.
- **One list of all computers, and one of them in view.** Fifteen cards one under the other made the page
  about 26,000 px long on a phone. A row has the figure of the computer, awake or asleep, its name and
  place, what it can do, its hardware on a wide screen, and how busy it is. The card beside the list has
  everything a card had. Below 961 px the card opens under its row, which stays at the top of the screen
  while somebody reads, and the page opens with the list alone.
- **A card stays in the page while it is out of view.** What somebody typed in Try it, the model, a running
  answer and its Stop are there when they come back, and two boxes can answer while a third is in view.
- **The list is short when somebody wants it short.** Tabs show all, online or offline boxes with their
  counts, a search looks through names, places, hardware, models and what a box can do, and the heads sort.
  A second press on a head brings back the gateway's order, online boxes first.
- **The rows stay put under a hand.** While the pointer or the focus is in the list a refresh writes the rows
  where they stand, and the order follows once they have left. On a narrow screen a card that is open holds them
  as well: when its box goes offline, the card stays where somebody reads it.
- **A row names what the models run on, with its own memory.** A graphics card shows its VRAM, and a Mac its
  memory. The memory of the computer beside a graphics card would read as the card's, so it stands in the card
  alone, where the whole line names each part.
- **The list is one stop of Tab.** Arrows, Home and End move in it, Enter shows a box, and the next Tab goes
  into its card. A screen reader hears what came in view. When the box in view leaves the network, a line
  says so where its card stood, until somebody picks another box.
- **`/dashboard#BOX` brings the card of that box in view,** past a search or a tab that hides its row, and
  opens the window when it was closed.
- **Without a key Try it is one button that leads to one.** The form comes with the key.
- **The map's computers have the faces of the landing page:** a smile while the box is online, an open mouth
  while it answers, closed eyes while it is offline, on a peer's map too. The knight stands beside `warden`
  on this gateway's map alone, since a box of that name on another gateway is somebody else's. A name is
  written whole wherever the drawing has room for it, on two lines when it breaks at a hyphen. With more than ten
  boxes on a phone they stand in two columns, a long name opposite a short one, and the drawing is 36rem high
  there, which gives each of fifteen boxes its name.
- **Lime marks what answers now.** Chat on the card in view is lime while its box is online and grey otherwise,
  where the link stays. On the cards of browser tabs, which stand side by side, it is grey. Send and Open Messenger are grey.
- **What waits is drawn.** Where a box or a browser tab will stand, a computer sleeps on a shelf beside the
  words that say what wakes one. Gateways that begin, such as Frankfurt, open with this page.
- **A typed text turns only itself round.** Names, models and hardware come from other people's computers
  and can hold letters that change the direction of a line. Each stands in a `<bdi>` of its own.
- **Pause motion stops the page's scripts as well as its sheet:** the console's smooth scroll, and the
  map's flights on both pages that have it.
- **Phones keep Maximize here,** where the frame leaves it out: the map, the console and the ledger show
  more on the whole screen.
- **A board among the computers says that there is room, with Share your computer.** The network needs
  more of them, and this is where people look at those it has.

## Consequences

- With fifteen boxes the page is about 9,000 px long on a phone. Each further box adds one row of about 70 px.
- Two boxes no longer stand side by side to compare. The rows show hardware and load of all of them.
- A card in the page but out of view loads no pictures until it comes in view.
- Three things need a press that were in sight before: Recent Activity, Top boxes and People
  online. The tab of each is on the first screen.
- The page needs `frame.js` for its tabs. Without scripts it has no figures, as before, and says so.
- `CT.figure` draws a box's computer on its card, awake while the box is online.
- Tests of the page open a tab before they take a picture of its part (`snapPart`).

## Options turned down

- **Clocks for Vancouver, Frankfurt and Singapore,** as in the drawing. A gateway declares no time
  zone, and the page shows no figure that nobody gave.
- **A window title that follows its tab.** The names of its buttons and its place in the taskbar would
  have to follow as well, while somebody may be about to press one.
- **Lists cut to what fits, with "and N more".** It hid boxes on a small screen, and somebody who
  wanted them had no way to them there.
- **A list that scrolls in a frame on a phone,** with the card under it. A finger that wants to pass it
  catches in it, and the card stands far from its row.
- **A card made when somebody picks it, and dropped after.** A draft and a running answer would go with it.
- **A press on a computer in the map picks its card.** It opens the Hero Profile, as ADR 0072 decided for
  both maps.
