# 0092. A wrong address has a page, and search engines have a list

## Status

Proposed. It extends ADR 0080 (one table of pages, each under the gateway's own address) and ADR 0082 (the
frame), and gives the steward's `feature-off` of ADR 0083 one more effect.

## Context

A wrong address on the site answered "404 page not found" as bare text, with no way on. The site had no
`robots.txt` and no `sitemap.xml`, so a search engine found the Hero Profiles and the pages of makers' games
by chance. Sev asked on 28 December 2026 whether every page is done, and wants all of them in one style.

Robots ask for thousands of addresses that never existed. A wrong address can hold a key that somebody pasted, or
words that somebody put into a link to have the site say them. A sitemap is a brighter light on people's
computers, as the front page is (ADR 0083).

## Decision

**Whoever asks for a page gets a page.** `web/lost.html` is an alley with an empty shop, a sleeping computer
behind its planks and a cat. It leads to the main page, the Showcase and the Messenger, to the form for a computer,
and to the human team (ADR 0089).

- The status stays 404. The page goes to `GET` and `HEAD` when `Accept` names HTML, and names JSON no higher.
- Everything else keeps the line of plain text: other methods, paths with an ending such as `.php`, hidden
  folders, and what programs call (`/v1`, `/dl`, `/_/`, `/mcp`, `/agent`, `/exec`, `/internal`). `/api/` keeps its
  JSON, and so do the box hosts and the gateway host.
- A link that somebody pasted with the end of its sentence, such as `/dashboard).`, gets the page too: a full stop alone
  is no ending of a file.
- **It repeats nothing of the address.** It counts a visit (ADR 0087) and is shared as `/404`, whatever was asked.
- **It names the nearest place that exists:** a page of the Start menu, a game of the showcase, or a computer. One slip
  of the keys is forgiven in a name of four letters, two from eight on and three from twelve on. A whole word of a name,
  or its beginning, counts as well, and a few other words lead to a page, such as "chat". The hint shows the site's own words for the
  place. Under `/showcase/` and `/hero/` the names there come first.
- The gateway writes and packs the page once, and keeps it. With a hint it is written for the request.
- Search engines are told to leave it out (`noindex`, in the page and in the header), and a browser asks again each
  time, since a page may stand there tomorrow.

**The gateway writes `/robots.txt` and `/sitemap.xml` from what it holds.**

- The sitemap has every page in the table of previews, our games and apps, the live ones of makers where the gateway
  takes them, and the Hero Profile of each computer that the front page shows. A box that is disabled, a test or taken
  off the front page (`feature-off`) stays out, and out of the hints.
- Each address starts with the gateway's own, as `og:url` does, so Frankfurt lists its own pages and its own computers.
- A date stands where the store has one: the day an entry was approved, and the day of a computer's newest badge,
  which its card shows already. The day a computer joined stays out, since ADR 0083 publishes it for its day as hero alone.
- `robots.txt` keeps robots off `/api/`, `/v1/`, `/mcp`, `/_/`, `/agent/`, `/exec/` and `/dl/`, and opens what the
  pages in the sitemap read to draw themselves: the public lists under `/api/`, such as `/api/boxes` and `/api/heroes`,
  and the messenger's sheet, script and pictures. Without them a search engine would read on every Hero Profile that
  the server cannot be reached. Keys, enrolling, rooms, presence and `/_/visit` stay closed: a robot that runs scripts
  would count as a visitor there. `TestRobots` reads the scripts of each page and asks for every address in them.
- The list of computers is read once a minute. Robots may keep the sitemap for ten minutes and `robots.txt` for an hour.
- When the computers or the entries cannot be read, the sitemap answers 503. A shorter list would say that the other
  pages are gone.

## Consequences

- On the laptop that ran the tests (28 December 2026) a wrong address costs 0.03 ms, one with a hint 0.2 ms, and the landing page 0.7 ms
  (`BenchmarkLost`).
- A page joins the sitemap with its entry in `web/preview.go`, which `TestEveryPageHasAPreview` asks for.
- The addresses of boxes answer as before, so each still serves its messenger page to a robot that finds it. Our lists
  leave them out.
- `feature-off` takes a Hero Profile off the list. The page itself stays open, and links to it work.
- `/hero/<name>` for a name that no box has still answers 200 with the page of every profile (ADR 0081).

## Options turned down

- **The wrong address on the page,** cleaned and escaped. The words in a link would then stand under our name, and a
  pasted key on the screen.
- **A redirect to the main page.** Search engines would read each wrong address as a copy of it, and the visitor
  would not learn what happened.
- **A script that looks for the nearest name.** It would need the list of computers in every such page, and do
  nothing without a script.
- **A sitemap compiled in.** Makers' games and computers come and go between releases.
