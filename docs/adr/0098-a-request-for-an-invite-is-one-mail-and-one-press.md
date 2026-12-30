# 0098. A request for an invite is one mail to the steward and one press on the desk

## Status

Proposed. It amends ADR 0089 (the landing page's three ways to ask for an invite open a form in place of an email) and
ADR 0090 (the gateway's folder carries a second kind of mail, and the desk makes the steward's invites).

## Context

Whoever wants to share a computer needs an invite code. The landing page asked them to write an email, with the
questions in a mail link. A mail link opens nothing on a computer without a mail program. The answer took Sev a
terminal, a command, and an email written by hand. Two members of the community asked for a form on 28 December 2026. Sev said
yes, and: "Don't overengineer the invites."

## Decision

- **The form is a window over the landing page,** at `/#request-an-invite`, and fills the screen of a phone. A name or a
  handle and an email address are enough. Computer, model, box name, where they heard of us and a message are optional. Once a
  request went, the page forgets it when the window closes or the visitor leaves: the next person at a shared computer
  may press Back.
- **A request becomes one mail to the steward.** The gateway checks it at `POST /api/invite-requests` and writes the mail into
  the folder of ADR 0090. The database and the log hold none of it, since a night's copy of the database lives for up to 407
  days (ADR 0061). The file goes once the mail is out. A mail that AWS does not take stays for as long as any other there, seven
  days at most.
- **The mail carries no power.** Our words and one link come first. Theirs stand quoted under them, on lines of their own, without
  control characters and with every link broken. A paragraph of more than 990 bytes goes in several lines, since a mail server
  (ADR 0097) may refuse a longer one.
- **The link holds the name, the address and the box name behind its `#`,** so they stay in the steward's browser. The desk
  shows them as unproven. One press makes the invite that `ct-gateway admin invite NOTE` makes, with the name as its note. The
  server hears the name with that press, and neither the address nor the box name.
- **The answer is the steward's to send.** The desk shows it in Sev's words, with a button that opens it in the mail
  program and one that copies it. The gateway writes to no visitor.
- **An address is one plain address.** Letters, digits and `. _ + - '` stand before the @. Whatever means something in a mail link is refused, by
  the gateway and by the desk, since anybody can write a link to the desk.
- **A name holds no web address.** The answer begins with the name and goes to an address that anybody may have typed, so
  "Hi, see https://..." would have the steward send a stranger's link to a third person. The form, the gateway and the desk
  refuse a name with `://`, `www.` or a site with a path. A bare name such as `ada.bsky.social` is somebody's handle and stays,
  so the steward still reads the name before the press.
- **The limits stand in one place,** at the head of `internal/gateway/invite_requests.go`: three requests in 24 hours from a network
  address, twenty from everybody together, three seconds between opening the form and sending it, and a length for each
  field. They live in memory and count apart from the Showcase's twelve mails. The same request sent twice makes one mail.
- **Against programs there is a field that no person sees, and the three seconds.** Our own page alone may send a request: a
  browser on another site is refused.
- **The email link stays wherever the form cannot work:** without JavaScript, on a gateway without the desk (an invite works on
  the gateway that made it), when no mail ever went out, when one has waited for 15 minutes, and when the day's limit is
  reached. When a request does not go through, the window writes what was typed into an email.

## Consequences

- A flood takes twenty mails and then the form for the rest of the day. The email link is there again until then.
- A restart of the gateway forgets the counts.
- When the topic is taken away from a gateway that mailed before, the form stays until the first request has waited for 15 minutes.
  The desk's first page says that a mail waits.
- A request exists in the mail alone. When the mail is lost at AWS or in a spam folder, nobody knows of it.
- The note of an invite holds the name that somebody typed, and the nightly copies have it.
- Whoever holds a session of the desk can make invites. Each lets one computer in, the desk's log has a line for each, and
  `desk-close` ends the sessions.
- After a rollback the page has the email links again, and the link in a mail leads to a desk without that page. The database is unchanged.

## Options turned down

- **Rows in the database, with a list on the desk.** The copies would hold names and addresses of strangers for more than a
  year, and the inbox is the list already.
- **Sending the invite to the visitor ourselves.** A form that mails an address which somebody typed can be aimed at anybody. It would also
  need a mail service with our name on it.
- **A CAPTCHA.** It asks people to prove themselves, and the common ones bring another company's script. The limits hold what a program can do
  to twenty mails.
- **Invites without a person who looks.** Each lets a computer into the network.
- **The code or a secret in the mail's link.** Mail programs and AWS would hold it, as ADR 0090 says.
