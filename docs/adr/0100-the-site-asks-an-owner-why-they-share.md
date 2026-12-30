# 0100. The site asks an owner why they share

## Status

Proposed

## Context

A shared computer has a field for a note of up to 160 characters, which its card and its Hero Profile show. On
29 December 2026 it was empty on all 17 computers: the steps for joining never asked, and "Edit profile" called it an
"Optional short note about this box". PeerTube asks everybody who sets up a server why they did, and shows the answer
([issue #513](https://github.com/economyofwisdom/communitytokens.org/issues/513)).

Sev decided on 29 December 2026 that the site asks "Why do you share it?" once a computer has joined, and that Sev
writes to the owners of today. The field, the route and the limit stay as they are.

## Decision

- **The last step of joining asks, under the owner key.** The key stays first. "Save my sentence" and "Leave it out" are
  two equal buttons. The line under the question says who reads the answer ahead of both. "Save it now" over the
  question speaks of the key, so the button and its answer name the sentence, and both answers remind of the key.
- **The page keeps a text with an owner key in it unsent.** The key was copied a moment ago and the field is right under
  it. Whoever pastes the key there would publish it, so the page stops at `ctk_` and says what it saw. "Edit profile"
  does the same for its three public fields.
- **Saving sends the sentence alone,** with `PATCH /api/boxes/{name}` and the owner key that the page holds. The name and
  the place stay as they were.
- **A computer that came back is asked when three things hold:** its owner typed the owner key in this visit, its public
  card loads, and the card has no sentence. When the card does not load the page asks nothing, since a sentence may be
  there. For this the page holds the accepted key in a variable up to the last step. Until now it dropped the key once
  the command stood there. A computer that proves itself with its box token is not asked: the page has no key to save
  with.
- **"Edit profile" asks the same question,** with the sentence that is there. The address `/hero/NAME#edit-profile`
  opens it at the question. The messages of the last step and Sev's letters lead there.
- **The Hero Profile sets the sentence apart** under "In its owner's words". Without a sentence the frame is gone.

## Consequences

- An older release runs on the same database, and shows the sentence as the note it was.
- The words "In its owner's words" stand over every description, also one that the steward writes with
  `ct-gateway admin profile`. With `--description ""` that command clears a sentence that breaks the Community Rules.
- The gateway's route still takes a text with a key in it from a program, since the route stays as it is.
- The sentence goes to the gateway alone. Addresses, the browser's storage and the count of visits hold none of it.

## Options turned down

- **Asking on each Hero Profile.** The page cannot know who its owner is, and visitors would meet a question that is
  meant for somebody else.
- **Asking beside the place, before the command.** The owner has no computer on the network yet, and that step has three
  fields.
- **Asking a computer that came back to paste its key again.** Its owner typed it a minute ago.
