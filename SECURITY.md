# Security policy

## Supported versions

Security fixes go into the **latest minor release** only. AgentHive
versions are `v0.MINOR.PATCH`: while the latest release is, for example,
v0.7.3, a fix ships as the next v0.7.x patch release. Older minor series
(v0.6.x and earlier) don't get fixes; upgrade to the latest release to
receive them.

## Reporting a vulnerability

Report it privately through GitHub's private vulnerability reporting:
[open a security advisory](https://github.com/vadimzharov/agenthive/security/advisories/new)
(the repository's **Security** tab → **Report a vulnerability**).

Don't open a public issue, pull request or discussion for a
vulnerability, and don't describe it in a commit message: public text
reaches every installation before a fix does.

## What to include

- **Affected version**: the exact AgentHive version (`GET /api/version`,
  or the bottom of the UI sidebar).
- **Configuration**: the relevant settings, such as `auth.mode`, the
  network policy mode, and the capabilities enabled on the affected agent.
- **Steps to reproduce**: minimal, repeatable instructions.
- **Impact**: what an attacker can do with it (read data, escalate
  privileges, reach another agent's namespace, leave the sandbox, and so
  on).

Remove hostnames, IP addresses and secrets from logs before attaching them.

## What happens next

The maintainer acknowledges the report in the advisory, assesses it, and
works on a fix there with you. The advisory is published once a fixed
release is out.
