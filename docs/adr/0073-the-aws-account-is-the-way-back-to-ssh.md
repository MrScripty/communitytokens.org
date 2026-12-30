# 0073. The AWS account is the way back to SSH

## Status

Proposed

## Context

Every operator action on a gateway goes over SSH: `deploy/deploy.sh` deploys,
and `deploy/admin.sh` runs `ct-gateway admin`, which opens the SQLite file on
the server. The public gateway has no route for an operator (ADR 0003).

`deploy/aws/create-infra.sh` opens port 22 to one address, the operator's at the
time it makes the security group. A rerun leaves the rule as it is. When that
address changes, SSH stops for all the gateways the operator reached from there,
and a key that floods the boxes cannot be disabled until it is back. `CLAUDE.md`
and `deploy/deploy.sh` told whoever met this to stop and leave the group alone,
and the repo gave no way back (#240).

The three gateways (ADR 0062) share one AWS account. The operator's AWS profile
holds the credentials that made the security groups.

## Decision

- **The way back to SSH is the AWS account.** The operator adds the new address
  to the port 22 rule, checks SSH, and removes the old one, for each gateway.
  Port 22 ends open to one address, as before.
- **The change is made by hand, by Sev.** An agent or a helper stops, reports
  and leaves the security group as it is, whatever AWS access the computer has.
- **It opens no new door.** Ports, server roles, accounts and gateway routes stay
  as they are.
- `docs/operations.md`, "When SSH is out of reach", holds the steps.

The three questions of #240:

- *Who besides the operator holds AWS access?* This stays with Sev. The repo
  names the operator alone. A second holder would end the wait when the operator
  is away, and would be able to change every gateway's server and address.
- *Does a public operator route add more risk than it removes?* Yes, with one
  operator who holds both SSH and AWS. The last section gives the reasons.
- *Should producers be able to refuse one key label?* This stays with Sev. Today
  a producer has `--vouched-only`, which closes a box to every consumer key
  without a vouch. A refused label would stop one key, and the same person can
  ask for another key with another label.

## Consequences

- There is nothing to build, pay for or keep patched.
- The way back takes a person with the AWS account and some minutes for each
  gateway. A flood goes on for that time. The per-key call limits (ADR 0039)
  still bound each key, and a producer can stop their box, and start it
  again with `ct-agent run --vouched-only`.
- While both rules stand, port 22 is open to two addresses. The last step
  removes the old one, and a person has to remember it.
- It mends a changed address. A lost SSH key, or a server whose sshd is down,
  needs another way: in the worst case a new server and a restored copy
  (`docs/operations.md`, "Restoring a gateway's database").
- **When SSH and AWS are both out of reach, the operator can change nothing.**
  Disabling a key, changing a limit, a deploy and a restore all wait, and the
  DNS records are in the same account. The gateways go on serving with the
  settings they have. The way on is to recover the AWS account with AWS.
- A second operator, or a flood that ran on because the operator could not reach
  AWS, is a reason to open this decision again.

## Options turned down

- **Session Manager.** It gives a shell through AWS with no open port, so a
  changed address would not matter. Each server carries one instance profile
  already, for the nightly copies (ADR 0061), and an instance takes one. Its role
  would need Session Manager's permissions beside its own, on a role whose rule
  is that it may add copies and do no more. `create-backup.sh` stops when that
  role holds another policy, so it would change too. The agent that Session
  Manager needs would have to be checked on each server and kept running. And it
  hangs on the same AWS account, so it helps in none of the cases where AWS is
  out of reach. It is the first option to look at again if the address changes
  often or the SSH key is lost.
- **A second fixed address in the rule.** It works without AWS, which the choice
  above does not. It costs a rented address or a VPN, a second address open to
  port 22 on every gateway all the time, and one more machine or account to
  guard. A fixed address that lapses goes to a stranger while the rule still
  names it.
- **An authenticated operator route on the gateway.** It is the one option that
  works with SSH and AWS both out of reach. It would put the power to disable
  keys and change limits on the public internet, behind a secret that works from
  anywhere, where today it needs the SSH key and the right address. It needs its
  own secret, rotation, limits, log and tests, and ADR 0003 keeps admin tokens
  off the web. That is more risk than the wait it saves while one person holds
  both other ways in.
