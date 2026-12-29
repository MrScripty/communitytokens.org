# 0091. Each subject on the site has a mail address of its own

## Status

Proposed. It amends ADR 0089, where one constant held the one address of the human team.

## Context

A review of the site found one person's address on its public pages, in `SECURITY.md` and in the code of
conduct. Sev asked on 28 December 2026 for addresses by role at communitytokens.org that all arrive in the
inbox that the team reads today, with no second account. The same day Sev asked for an address of its own
for donations, and for answers that come from the address somebody wrote to.

## Decision

- **An address says what the mail is about.** Each stands where its subject comes up:

  | Address at communitytokens.org | Where it stands |
  |---|---|
  | `sysop` | `/sysop`, a box to be left off the front page, the code of conduct |
  | `compute` | the share door of the landing page: invite codes and joining |
  | `showcase` | the form for makers, its help and a lost key, and the report of an entry |
  | `donations` | the line for giving by email on `/donate` |
  | `security` | the security page and `SECURITY.md`, for vulnerabilities |

- **They are aliases of one mailbox.** Google Workspace holds communitytokens.org as an alias domain, so an
  alias costs nothing and needs no sign-in of its own. `sysops`, `support` and `partners` arrive there too
  and stand on no page yet.
- **The domain can prove its mail.** Its DNS names Google for incoming mail and has records for SPF, DKIM and
  DMARC, so another server can check an answer from one of these addresses.
- **The addresses in templates are constants in `web/sysop.go`.** The landing page, the page of an entry, the
  form for makers and `/sysop` take them from there. `/donate` and the security page are plain files and
  name theirs in the text.
- **Every gateway's pages carry the same addresses,** as they carried the one before. The human team is one
  for all gateways. `TestPagesNameTheirOwnGateway` allows these addresses and still refuses the hub's host
  as a gateway's own.
- **Tests hold the pages to it.** `TestRoleAddresses` gives each page the addresses it may name.
  `TestNoPersonalAddress` fails when a file of the site holds an address at economyofwisdom.com.

## Consequences

- The mail for a role can go to somebody else later with a change at Google, and the site stays as it is.
- The old address keeps working for whoever has it. It remains in the history of this repository.
- The new addresses are public and may draw spam. A filter can sort by the address that was written to.
- If the alias domain or its DNS records go, mail to every address on the site stops. The records are in
  Route 53, in the zone of communitytokens.org.

## Options turned down

- **A mailbox for each role.** Each would cost a seat and need somebody to look into it.
- **One address for everything.** It would hide one person's address too, and leave the sorting to whoever
  reads the mail.
- **A form for invite codes.** It needs storage and a limit against spam. It may come later.
