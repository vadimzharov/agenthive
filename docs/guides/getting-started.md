# Getting started

AgentHive runs coding agents as isolated instances. Each instance has an owner,
a generated ID, and its own Kubernetes namespace. This guide takes you from
the admin UI to your first instance and shows where to go next.

## Open AgentHive

Open the URL supplied by your administrator. With local authentication, sign in
with your account. In proxy mode, use the identity provider configured by your
organization. In `auth.mode=none`, anyone who can reach AgentHive has admin
access; use that mode only in a suitably restricted environment. See
[Installation](../installation.md) and [Security](../security.md).

## Create an instance

In **Agents**, choose **New agent** and follow the steps:

1. Choose a name, agent type, and persistent or task mode.
2. Optionally attach repositories, credentials, and skills that you can access.
3. Review capabilities and exposure settings, then create the instance.

The create dialog checks fast validation errors before it closes. A successful
create may take time to become ready: watch the instance phase in Agents and
open it when it is `Running`. The REST API create call normally returns
`202 Accepted` while AgentHive applies the instance; `?wait=true` waits for
completion and returns `201 Created` on success. See [Conventions](conventions.md)
for safe API examples and [Create and edit an agent](../create-edit-agent.md)
for every dialog option.

Choose persistent mode for an agent you will return to. Choose task mode to
run a one-shot instruction and inspect its result. Task mode does not provide
the same long-running interactive surfaces as a persistent agent. See
[Agent lifecycle](../agent-lifecycle.md).

## Find your way around

- **Agents** lists instances you can access. Open one to use its agent UI,
  terminal, browser, or other enabled surfaces.
- **Settings** contains saved credentials, repositories, LLM endpoints, and
  other shared configuration. Secret values are write-only after saving.
- **Harness** contains capability definitions and fleet-wide defaults for
  administrators.
- **Docs** includes the [UI guide](../ui-guide.md),
  [installation and upgrade instructions](../installation.md), and the
  [REST API reference](../api.md).

Instance names are not Kubernetes namespace names. Use the instance ID shown
in AgentHive when working with API routes or cluster resources. A non-admin
user can access only their own instances; admins can access all instances.

## Next steps

- [Create and edit an agent](../create-edit-agent.md)
- [Conventions for API clients](conventions.md)
- [REST API reference](../api.md)
- [Security model](../security.md)
