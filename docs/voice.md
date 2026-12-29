# The voice of Community Tokens

For whoever writes words that a visitor reads: people and coding assistants. The decision behind it is
[ADR 0096](adr/0096-the-site-speaks-as-one-person-to-another.md). `TestVoice` in `web/voice_test.go` holds the word list
on the pages and in the scripts.

## Who we talk to

Somebody who is here for the first time and is no engineer. They heard of public AI from a friend, they have a phone
or an old laptop, and they wonder whether this is for them. We are the neighbour who opens the door: glad that they
came, clear about what happens here, and honest about what can go wrong. Engineers read the same words and lose
nothing by it, since a term they need stands beside its plain meaning or one page further on.

## Five rules

**1. Begin with the person.** Say what somebody can do or get, then how it works.

- Before: "Independent community gateways run by local stewards that enrolled at gateway.communitytokens.org and opted in to share live capacity here."
- After: "Community gateways, each run by a steward of its own. They joined at gateway.communitytokens.org, and their stewards chose to show here what is online."

**2. Invite.** Ask people to take part, and name every way in, with a computer, with money, with time or with an idea.

- Before: "This is the way to give money or compute." and the button "See how to give"
- After: "Help grow our shared AI network with funding or computing power." and the button "Ways to contribute"

**3. When something goes wrong, say what happened and what to do next.** Nobody is to blame, and somebody always has a
next step: a button on the page, a minute to wait, or the Sysop.

- Before: "invalid owner key"
- After: "This owner key does not fit the box. Check the key and the name of the box, and try again."

**4. Use the short, everyday word, and one word for one thing.** A sentence holds one idea.

- Before: "Downloads the latest ct-agent, checks SHA256SUMS, runs a version check, swaps the binary atomically, and restarts any active user service."
- After: "It downloads the newest ct-agent, checks it against SHA256SUMS, tries it, and puts it in place of the old one. If ct-agent runs as a service, the service starts again."

**5. Stay true.** Promise what is built. Leave out praise of ourselves, and give a limit as plainly as a feature.

- Proposed: "Messages" as the name of the page for writing to us, which sounds like an inbox
- Built: "Message", since the page opens a message in the visitor's own email app

## Word list

| Say | In place of | Why |
|---|---|---|
| message; email where it is one | mail, mails | People send messages. "Email" stays where the thing leaves from an email app or arrives in one, because that is what happens |
| message us, message the Sysop | write to us | One name for one way. "Write to" may stand before an address that is printed there |
| contribute, support, help | give money, how to give | It invites, and it covers computers, time and ideas |
| feedback; "something did not work" | fault | A person tells us what they saw and carries no blame |
| a security problem | weakness, weak spot | Everybody knows what to report |
| the owner of the computer, a volunteer, somebody who shares | producer, compute provider | "Producer" is our word for a role in the code |
| you, people who ask, other people | consumer | They are people who ask a question |
| a shared computer; box | node, machine, server | The FAQ explains "box", and the maps, the dashboard, the messenger and the owner's pages use it. "Node" stays in the names BrowserNode and Execution Node |
| join; bring back a box of yours | enroll, re-enroll | The page says what happens to the computer |
| the code, the command that works once | enrollment code | It is what stands on the screen |
| what does not fit, and what does | invalid, malformed | It says how to put it right |
| what happened, and the next step | failed, rejected, aborted, denied, forbidden | These end the talk |
| "That did not go through. Try again in a minute." | "The server refused it." | A server refuses nobody |
| "We do not know this key." | "invalid key", "refused this key" | The person sees what to check |

Programs read the gateway's own answers, such as `invalid key` and `rate limit`, so the API keeps them
([web-apps.md](web-apps.md)). A page shows them through `SAID` in `web/common.js`: a new answer that a visitor can meet
gets its sentence there.

## Retro words that stay

Sysop, BBS, Messenger, box, gateway, steward, SecurityFAQ.exe and the other .exe windows, Hall of Fame, Insert compute.
They are the look of the place and part of its charm. The words around them carry a newcomer: a sign says "Message the
Sysop", and the line under it "Contact our human team".

## What warm words must never blur

- **Volunteers can read prompts.** The page says so before the first question: whoever shares the computer that answers
  can read what somebody sends.
- **A key is a secret.** We show it once, and whoever has it can use it.
- **Something went wrong.** An error says that it is one, on the first line.
- **A figure has a source.** It was detected, declared or counted, and a value that we lack stays empty.
- **What we cannot promise:** speed, hours, a reply by some time, a filter for children.
- **What costs money** says so where one presses.
- **The Community Rules, the notice that comes with a key, and the words on tax receipts** are agreements. Sev decides on
  a change to them.

## The rest of the rules

Dashes, contrasts, spelling and the words that we leave out stand in [CLAUDE.md](../CLAUDE.md) under "House prose rules" and
"What the site shows". Buttons begin with a verb and name what happens. Headings are in sentence case. A link that says
"Learn more" has a name for screen readers that says about what.
