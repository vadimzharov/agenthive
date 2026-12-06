# Security Policy

## Supported Versions

Only the **latest minor release** receives security fixes. AgentHive uses
calendar-versioning minors (v0.7.x, v0.8.x, …): if the latest release is
v0.7.3, only agents running v0.7.x will get a v0.7.4 with the fix. Earlier
minor series (v0.6.x and below) are not patched. Upgrade to the current
minor series to receive security updates.

## Reporting a Vulnerability

Report security issues privately through
[GitHub Advisories](https://github.com/vadimzharov/agenthive/security/advisories/new).
Do **not** open a public issue, pull request, or discussion for a
vulnerability -- it may expose the problem to users who haven't had time to
patch.

## What to Include

Help triage and reproduction by including:

- **Affected version** -- the exact AgentHive version (from `GET /api/version`
  or the UI).
- **Configuration** -- relevant settings such as `auth.mode`, network policy
  mode, and any capabilities enabled on the affected agent.
- **Steps to reproduce** -- minimal, repeatable instructions.
- **Impact** -- what an attacker can do with this vulnerability (data access,
  privilege escalation, cluster escape, etc.).

## What Happens Next

The maintainer will acknowledge the report, assess the issue, and work on a
fix. If the report is valid, a patched release will be published and a GitHub
Security Advisory will be created. A response time target is being decided.
