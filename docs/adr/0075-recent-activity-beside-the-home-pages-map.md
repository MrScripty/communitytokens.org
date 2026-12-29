# 0075. Recent activity stands beside the home page's map

## Status

Proposed. It amends ADR 0071: the home page makes one more read every ten
seconds, and shows what the boxes did. Amended by ADR 0079: the window has a new
place, and shows three lines on a phone and on a low screen, and two on a small
laptop. What an engine did not report is a dash where a line has one row.

## Context

The map on the home page shows which boxes are online. The dashboard's Live
Console shows what they do, and a first-time visitor does not see it. April and
Ryan proposed a few events beside the map (#452).

The journal, `GET /api/activity`, holds no prompt or answer text. It is also
noisy. Of the newest 200 events on 27 December 2026, 43 were calls a caller left
or the gateway refused, and 38 came from two restarts of the gateway, which drop
every box and take it back within seconds. A line for each event would hide the
calls.

## Decision

- **A small window, Recent Activity,** with at most five lines, newest first,
  each with how long ago it happened. With two columns it stands under the five
  buttons, beside the map. With one column it comes last, under the first screen.
- **Three kinds of event.** A box came online. A box went offline and has stayed
  so for two minutes. A box answered a call (status 2xx).
- **One line a box for its calls.** A line counts the calls the box answered in the
  last hour and adds up the tokens its engine reported: "sev answered 12 calls,
  3,400 tokens". Where some calls had no report the line says how many had one,
  and where none had it says "tokens not reported". The line stands at the time of
  the latest call. A box also has one line at most for coming online and one for
  going offline.
- **Left out, and on the dashboard:** calls refused, cancelled or failed, badges,
  what is older than an hour, and a drop shorter than two minutes with the return
  that ended it. An agent waits at most 30 seconds between tries, so a restart of
  the gateway leaves no line. The window links to the dashboard's Recent Activity.
- **A quiet network says so** in one line, with what came before the quiet hour
  when the feed still has it. A restart of the gateway leaves that line as it was.
- **One height.** The window has the height of five lines from the first paint, more
  where a narrow window wraps them. The lines then push nothing down when they come,
  and a link from another page to a part of this one stops at that part.
- **The gateway's clock.** The hour, the two minutes and every "min ago" count from
  the `Date` of the answer, so a visitor's wrong clock changes nothing.
- **A box lights up on the map** when it answers a call while the page is open,
  with the map's own flash (ADR 0060). What the page reads as history lights
  nothing, and neither does a call more than a minute old. The flash blinks only
  where nobody asked for less motion.
- **One read in the same poll.** The first asks for the newest 200 events, the
  gateway's most. Later ones ask for what came after `next_after`. The poll stops
  while the tab is hidden. The page keeps at most 500 events.
- **Starting afresh.** The gateway gives the journal's end as `next_after`, also to
  a page that is past it, as after a database is put back from a backup. When the
  end is behind the page's place, or a full page of 200 comes back, the page reads
  the newest 200 again and drops what it had. So a poll makes two reads at most.
  When the events it has reach back less than an hour, the window says how far its
  counts go: "In the last 20 min", or "In the last 25 s".
- **A failed read** keeps the lines and gives the time they are from, on a line of
  the window's own.
- **Shared words.** `web/common.js` words an event for both pages. The dashboard's
  text is unchanged.
- **Box names are plain text,** as in the dashboard's lines. The map and the list
  under it link to each Hero Profile (ADR 0072).
- **Quiet for a screen reader.** The window is a heading, a list and one link. Its
  status line, which speaks when a read fails, is the only live region. A refresh
  keeps the rows that stay.

## Consequences

- A visitor's first read of the activity was 38 KB on 27 December 2026. A read
  with nothing new was 33 bytes, and each event adds about 190. The box list, at
  52 KB a poll, stays the page's main cost until #288.
- A box that goes offline shows two minutes later. Its picture on the map changes
  at the next poll.
- A journal put back from a backup that has already grown past the page's place
  looks like any other. The page then goes on from its place, and its older lines
  stand until their hour is over.
- With two columns the two smaller buttons, Get an API key and Community showcase,
  share a row where they stood one above the other. It is the one change to the five
  buttons, and it makes the room for the window. The headline stands closer to its
  neighbours on a screen up to 1100 px high, and the mascots are under the window.
- At 1440x900 the map, the five buttons and five lines are on the first screen. Long
  names that wrap can push the last line off it. For a visitor who asked for less
  motion the headline stands on three lines, and the lower part of the map and of the
  window is under the first screen.
- On a quiet network the window has empty space under its one line.
- Names longer than usual, and the line of a read that failed, can still make the
  window taller.
- With one column a tall screen gives its spare height to the map, so the window
  begins under the first screen.

## Alternatives considered

- Every event on its own line, as the console has it: the restarts and refusals
  above would fill the window.
- One line for calls in a row by one box: two boxes that take turns, as the pool
  has them do, would never share a line.
- A gateway endpoint that groups the events: another public answer to keep, for a
  sum the page can make from the one that exists.
- The visitor's clock for the times: a clock an hour fast would call a busy
  network quiet.
