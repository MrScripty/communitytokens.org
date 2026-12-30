# 0089. A message to the human team leaves from the visitor's own mail

## Status

Proposed. It amends ADR 0079 (the menu of the landing page and where it folds) and
ADR 0078 (the form for makers has help beside it).
Amended by ADR 0099: a request for an invite has a form, and leaves by email where that does not work.
Amended by ADR 0096: the subjects, the buttons and the notes at the desk have other words, and "Open it in my email" is
"Open in email app". Amended by ADR 0091: each subject has an address of its own, and the help of the form writes to the
Showcase's.

## Context

Feedback on the site that Sev asked to have built, 28 December 2026: a new visitor
should see at once how to reach a person, a maker should get help in the middle of
the form, and asking for help should read apart from giving. Until then the menu had
"Support", which leads to the page for giving, and the way to a person was a mail
address on some pages. A complete private messaging system is for later. Sev asked
for the change "while still keeping a world-class design".

The site has no way to send mail, and a form that took messages would need storage,
a limit against spam and a rule for how long it keeps what people wrote.

## Decision

- **Four ways, each with one name.** Support Public AI is for money and compute.
  Message the Sysop reaches a person. Need help? stands in the middle of the form for
  makers. The messenger is for AI, and one line at its foot leads to the sysop.
- **`/sysop` is the reception desk of the place.** Its sign says "Message the Sysop"
  and "Contact our human team", so whoever has never met the word sysop reads what it
  means. It has the look of the Showcase and the landing page (ADR 0077, ADR 0079):
  a lobby at night with the city in its window, a lamp that is lit, and a terminal
  that holds the message. `tools/art/desk.py` draws the furniture.
- **The page sends none of the words.** The visitor picks one of six topics, writes, and presses
  "Open it in my email": a mail link opens their own mail program with the address,
  the subject and the text. The gateway sees none of it, stores none of it and asks
  for no key. On a gateway that counts visits (ADR 0087) a visit to the page counts like
  any other, so the page speaks of the words and claims nothing wider.
- **Mail on the web opens in a tab of its own.** Where a web page handles mail links, as
  Gmail does for many in Chrome, it takes the place of the page with the link, and what
  was typed there is lost. So the link asks for a new tab in browsers where that can
  happen, which are those with `registerProtocolHandler`.
- **It works for whoever has no mail program.** The address stands there as text and
  one press copies it. Another press copies the whole message with its address and
  subject, and the page says what to do then. Where a browser refuses to copy, the
  page selects the address and says so. Without scripts the address and a mail link
  remain.
- **A long message goes by the clipboard.** Some systems open a mail link of about
  2000 letters at most, and a letter outside the Latin alphabet takes six or more. Over
  1900 the link asks for the message to be pasted, and the press copies it.
- **The address is one constant,** `web.Inbox` in `web/sysop.go`. The templates write
  it into `/sysop` and into the help of the form, and the scripts read it there, so a
  new inbox is a change of one line. `TestInbox` holds the files to it. The mail links
  from before, for invite codes, reports, gifts and lost keys, keep their own.
- **The pages speak of "our human team".** They name no person, and they promise no
  time, no number of people and nobody who is online.
- **Need help? is always in reach while somebody fills in the form.** On a laptop it is
  a strip over the form that stays at the top of the screen. On a phone it is a button
  on the shelf under the small box, which stays there already, so it takes no room of
  its own. On a screen too low for the box it has a strip. A field that somebody types
  in is never under it.
- **It opens in the page.** The form stays as it is. The maker sees the whole message
  and can change it before it leaves.
- **Joining has help too.** Under each step for sharing a computer stands "Need help
  joining?" with a link to the desk, which opens in a tab of its own with that topic. The
  steps stay, and with them a command that works once.
- **The message says three things from the form:** the kind of work, its link and the
  step. The script reads these by name, from what the form shows, and reads no other
  field. A link with somebody's login or a key in it stays out.
- **A key never leaves with a message.** Whatever starts like a secret of ours
  (ADR 0005), the code in an invite link and the code in the command for joining are
  replaced by "[key left out]" in the mail link and in the copy, wherever they were typed. A note says so.
- **In every menu the two stand together,** one above the other at the end of the row,
  behind a groove. That takes the width of one, so the pages stay on one line from
  1200 px on. The badges page, the leaderboard and the security page have the longest
  menus, and from 1200 to 1279 px and from 1900 px on the two have a line of their own
  there. "Contact our human team" is the second line in the Start menu and wherever a
  menu is folded or broken, and the link's title elsewhere.
- **Where the menus fold.** The landing page folds up to 1200 px, where it was 1159 px.
  The Showcase's head folds its pages below 1440 px, where it was 1361 px, and keeps
  the two in sight down to 841 px. The dashboard's buttons stand in two rows of five
  from 1200 px on, which leaves its heading one line and its head no taller.
- **The feet of all pages lead to "Message the Sysop, our human team",** and so do the page for giving and the
  page on security and privacy.

## Consequences

- We learn of a message when it arrives in the inbox. A visitor who gives up at their
  mail program is lost to us, and we cannot count them.
- Whoever writes shows us their mail address, as with any email.
- The public address may draw spam. It stood on the site before.
- On a laptop of 1361 to 1439 px the Showcase's pages are behind Menu now.
- `showcase.js` loads three small files more once somebody comes near the form:
  `letter.js`, `showcase-help.js` and `showcase-help.css`. Without them the help is a
  link to `/sysop` in a new tab.
- A message from the form can be read by whoever runs the maker's own mail, as every
  email can.

## Options turned down

- **A form that the gateway sends or stores.** It needs a mail service or a table, a
  limit against spam, and a page on what is kept and for how long. It may come with the
  private messages.
- **A chat window for help.** Someone would have to be there, and the page would promise
  it.
- **One "Help" link in the menu.** It would lead some to the page for giving again.
- **A round help button that floats over the page.** It covers what is under it.
- **A lobby with the message in a grey window beside the sign.** It was the other
  mock-up. The one that was built shows more of the city and the lamp, and on a phone
  most of the form on the first screen.
