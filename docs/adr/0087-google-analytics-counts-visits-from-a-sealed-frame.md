# 0087. Google Analytics counts visits from a sealed frame

## Status

Proposed.

## Context

Sev, 28 December 2026: "there would also be Google Analytics. We need analytics scripts to see how
many people are coming and looking at it. Every page."

The usual way is to load Google's `gtag.js` in each page. Our pages hold API keys, owner keys and
invite codes: in fields, in the memory of scripts, and in the part of the address after `#`. A script in
the page reads all of that, and Google decides each day what the script does. The site's policy allows its
own scripts alone.

Three facts about Google's script shaped the rest. They were read in the copy of 28 December 2026 and seen in
Chrome 159 with a server on the same computer in Google's place:

- `client_storage: "none"`, the old setting for a count without cookies, is gone from the script.
- The script sends nothing when it cannot write its visitor number into a cookie. In a sandboxed document it
  loads, reads its commands and stays silent.
- With `analytics_storage` denied it sends, and Google keeps such hits out of the reports, using them to model
  figures for sites with much more traffic than ours.

## Decision

- **Google's script runs in a document of our own, `/_/visit`, and nowhere else.** Its policy has
  `sandbox allow-scripts` without `allow-same-origin`, so the browser gives it an origin that nobody
  shares. It reaches neither the page around it nor cookies nor storage, and it can move no page and open no window.
  Each page loads it in a hidden frame, sandboxed the same way.
- **The pages' policies stay as they were.** `default-src 'self'` already lets a page frame its own host.
  The frame alone may speak with Google: the tag's host and those of Analytics, from Google's
  [list](https://developers.google.com/tag-platform/security/guides/csp) for Analytics without its features
  for advertisers. That list has all of `google.com`; ours has `analytics.google.com`.
- **Google hears of no cookie of its own.** A browser that is signed in at Google would send Google's cookies
  with the script and with every count, and so name the visitor: a sandbox alone leaves that as it is. The
  frame is `credentialless`, and its document has `Cross-Origin-Embedder-Policy: credentialless` for browsers
  that know the header alone, Firefox on a desktop among them. Safari and Firefox for Android know neither, and keep the
  cookies of other sites back or apart by themselves.
- **The keyboard stays with the page.** A hidden frame of another origin can take the focus, and then hears each key.
  Chrome refuses that to a sandboxed frame. For any other browser `web/visits.js` removes the frame as soon as it has
  the focus.
- **The page tells, and the frame asks for nothing.** `web/visits.js` sends the public address and the
  title that the gateway wrote into the page for shared links (ADR 0080), with "Hero Profile" in place of the name
  that an owner typed for a box, the origin of the referrer, three `utm_`
  words, a number for the visit, and names from a fixed list. It never reads the address of the page beyond
  those words and whether the fragment starts with `#invite=`.
- **A notepad in memory takes the place of the cookie.** The frame's script of ours defines
  `document.cookie` and `window.origin` for Google's script before it loads. What is written there goes away with the
  frame. The browser enforces the sandbox whatever these two say.
- **A visit is what one tab opens on the site, one page after another.** Its random number lives in the
  page's memory. On the way to another page of the same address it crosses in `window.name`, which the next page
  empties at once. Chrome leaves `window.name` for the next site to read, so a move elsewhere empties it
  first. The Navigation API tells the two apart; in a browser from before 2026 each page is a visit.
- **The steward switches it.** `ct-gateway admin analytics-id G-XXXXXXXXXX` stores the ID, and `off` removes it. The
  setting is empty at first, so tests, local runs and other people's gateways send nothing.
- **Every page gets it without being named.** The gateway marks the request, and the line with the script is added
  where pages go out. `TestVisitsOnEveryPage` opens a page of each kind, and `TestPagesGoOutOneWay` fails when
  a new way to write a page appears.
- **Global Privacy Control and Do Not Track are obeyed:** such a browser gets no frame.
- **Google's features for advertisers are off,** by consent mode and by the settings for signals and personalization.
- **It waits.** The frame loads after the page's `load` event, when the browser is idle.

## Consequences

- Views, countries, devices, sources and the counts of steps are sound, less the visitors who block or refuse.
- Users are visits: somebody who returns counts again. Engagement time and bounce rate mean nothing here.
  `docs/operations.md`, "Counting visits", explains each figure to the steward.
- The notepad rests on how Google's script works inside. When Google changes that, the count may stop, and nothing else
  breaks. `TestVisitsWithGooglesScript` runs a copy of the script that is fetched by hand; the repository holds none.
- Google sees the network address of each visitor who is counted, and by default works out the city. Whether that
  takes a consent banner in the European Union is a question for a lawyer, and it matters most for Frankfurt.
  `docs/operations.md`, "Before switching it on", lists the questions.
- Should Google's script turn hostile, it keeps what any such script in a sealed frame has: it knows what this record lets
  the page tell, it can send false figures to our property, and it can use the visitor's processor and connection
  while the page is open. It reaches no key, field, address, cookie or storage of ours
  (`test/browser/visits_hostile_test.go`).
- The Measurement ID is public, so anybody can send false figures to the property without our pages.
- The frame has no cache that outlives it, so each page fetches Google's script anew: about 160 KB, once the page has
  loaded.
- Google's terms forbid changing its script and passing on what names a person. The script runs unchanged, on a notepad of
  ours; the name of a box is in its address, and an owner may have chosen their own.
- The published pages of members (`/api/showcase/{id}/preview`) run no script and are not counted. The apps at
  `*.app.communitytokens.org` are sites of their own.
- A page that the browser keeps and shows again on Back counts no second view.

## Options turned down

- **Google's script in the page.** One change at Google, or one stolen account there, would read every key.
- **A second host with cookies, such as `visits.communitytokens.org`.** It would recognize people who return, and it would
  store a number on their computer for that, which calls for consent.
- **The gateway sends the visits itself, by Google's Measurement Protocol.** It needs a secret on the server and
  would pass visitors' addresses on from there. Google offers it to add to a tag's data, and the gateway's
  unit reaches loopback alone.
- **Our own count in the gateway.** It would need no other company. Sev asked for Google Analytics.
- **`analytics_storage` denied.** Google's reports would stay empty.
