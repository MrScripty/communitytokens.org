# 0096. The site speaks as one person to another

## Status

Proposed. It amends ADR 0089 (the words at the reception desk: its subjects, its buttons and the notes beside it).

## Context

Two community members sent Sev feedback on the words of the site on 29 December 2026, above all on `/sysop`. The retro
look and words such as Sysop and Messenger should stay, and everything around them should welcome somebody who is
here for the first time and is no engineer. A reading of all pages found role names from our code (producer, consumer,
node), subjects that begin with what is broken ("A fault on the site"), and answers of the gateway that the pages showed
as programs get them ("invalid owner key").

## Decision

- **[docs/voice.md](../voice.md) is the voice of the site:** whom we talk to, five rules, a word list, the retro words
  that stay, and what warm words must never blur. People and coding assistants write by it.
- **At the reception desk** the six subjects are Technical support, Join our compute network, Showcase your creation,
  Website feedback, Partnership opportunities and General inquiries. The button says "Open in email app", and the taskbar
  "Message". The feedback proposed "Messages", which would promise an inbox that the page does not have.
- **Links from before go on working.** `/sysop#fault` chooses Website feedback, which is `/sysop#feedback` now.
- **The way to report a security problem stays in sight there,** as a link to the rule with the address,
  `/security#report`. The feedback had it on the page behind. Somebody who found a hole must find the way at once.
- **The gateway keeps its short answers, and the pages say them in our words.** Programs read `invalid key` and `rate
  limit`. `SAID` in `web/common.js` has what a visitor reads: what happened, and the next step.
- **Five principles open the Community Rules,** in the words of the two members who wrote them: "People before prestige.
  Contribution before competition. Collaboration before confrontation. Accessibility before jargon. Community before
  clout." One sentence of ours says that "before" rules out neither half. The five rules stay under them.
- **Two agreements changed, by Sev's decision of 29 December.** The notice that comes with a key says "a volunteer's own
  computer, whose owner can read them" in place of "the producer's own computer, which can read them". The rule on
  moderation gives stewards alone the power to pause or remove, since owners never had it, and says how to object.
- **A test holds the word list.** `TestVoice` reads every page and script of a visitor's and names the few places where a
  word stays. `TestGatewaysShortAnswers` fails when the gateway stops giving an answer that `SAID` knows.

## Consequences

- A new message on a page passes the word list, or gets an exception with its reason in `web/voice_test.go`.
- Whoever changes the text of a gateway's answer changes `SAID` too.
- Somebody who asks for help quotes our sentence, and the logs and the API have the short answer. The list leads from
  one to the other.
- The steward's desk, the API, `ct-agent` and the documents for engineers keep their terms.

## Options turned down

- **Friendlier texts in the API itself.** Callers and `ct-agent` compare them.
- **A site without the retro words.** They are the place.
- **A guide without a test.** The next page would bring the old words back.
