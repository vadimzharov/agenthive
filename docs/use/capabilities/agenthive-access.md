# AgentHive access

The AgentHive access capability lets an agent create and manage its own
child agents through AgentHive. It is unavailable when authentication is
off (`auth.mode=none`) and cannot be added to a child agent, so the
hierarchy has only one level.

## How to enable and configure

Add **AgentHive access** on the **Capabilities** step. Open **Configure**
to set the **Max concurrent children** (capped by the fleet's maximum
children limit).

![AgentHive access added, with its Max concurrent children setting](../../images/access-capability-settings.png)

The **Children can be created** setting lets you allow any setup or restrict
the agent to selected Agent Templates. In **Only from these templates**, add
the templates the agent may use. Built-in templates can be added here just
like personal or shared ones. The template fixes the child's setup; the
orchestrator supplies only the template's open parameters.

![AgentHive access capability settings showing the "Only from these templates" restriction with a template selector](../../images/access-template-restriction.png)

Children inherit the parent's owner, are removed with the parent, and
finished task children are cleaned up after the configured fleet TTL
(24 hours by default).

### Choose a toolbox for child agents {#choose-a-toolbox-for-child-agents}

A child doesn't need the parent's toolbox. When the orchestrator creates a
child, it can name an image from the toolbox catalog in
`capabilities.toolbox.image`: `Minimal` for a child that reviews or edits
files, `Kubernetes` for one that debugs a cluster. Without a name, the child
gets the default image. A template can fix the toolbox for the children
created from it. See [Toolbox](toolbox.md) for what each image contains.

## Persistent children and follow-up requests

A persistent child keeps its clone and conversation between tasks. Set
`continueTask` to resume its conversation; all tasks in the chain share one
session, so continuing an older task does not create a branch. Continue the
newest task that can be continued. Persistent children count toward **Max
concurrent children** and stay running only when your prompt tells the parent
to keep them. See [One ongoing conversation with a worker](../../examples/permanent-workers.md#one-ongoing-conversation).

## How it works

The agent receives an instance-scoped API key that can read its own agent
record and manage only its direct children. The key has no expiry. The
agent reaches AgentHive through the internal HTTPS listener
(`AGENTHIVE_URL` and `AGENTHIVE_CA_FILE`).

The agent can use the `ah` CLI (installed at `/opt/agenthive/cli/ah`) for
convenient access: `ah get`, `ah create`, `ah wait`, `ah handoff`,
`ah logs`, and `ah delete`. The key file is at
`/etc/agenthive/access/api-key`. See the [CLI reference](../../reference/cli.md).

`GET /api/credentials` lists credentials visible to the key owner's regular
user view, including when the owner is an admin. For child creation, an
admin-owned key can attach credentials allowed to its admin owner; use
`GET /api/credentials?attachable=true` to see those choices. See the
[security reference](../../reference/security.md#instance-api-keys) for the
visibility rules and their implications.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: yes
- **Authentication**: requires `auth.mode=local`, `auth.mode=oidc` or
  `auth.mode=proxy`
- **Parent only**: cannot be enabled on a child agent

## Security

- The instance key is children-only: apart from reading its own agent
  record, it can't read or change any agent other than the orchestrator's
  direct children.
- An orchestrator can attach credentials, repositories, custom skills, and
  saved configs to children. A child can use what it receives and can
  consume compute. Give the orchestrator only the permissions it needs,
  set a modest child limit, and treat its output as sensitive.
- When children are limited to templates, their task rounds cannot add
  repositories; each child uses the repositories its template sets.
  Continuations, handoff requests, workdirs, and timeouts remain available.
- Deleting the parent cascades to children. The delete preflight refuses
  to cascade when any child has deletion protection enabled.

An updated agent reports task completion to AgentHive, which can then check
the run promptly. An agent created before this update keeps the existing
five-second checks until it is updated. In v0.10.7, **Update available** is
not shown for this change; **Edit** the agent, save it, then **Restart** it.
From v0.10.8, agents that have `ah` show **Update available** once for the
CLI update. After **Update**, restart the agent to install the new CLI.

## Egress presets for children

When the fleet **Agent egress** switch is **Restricted**, the parent's
edit dialog shows **Egress presets children may use** on the Network
step. It defaults to the parent's own presets. A child agent created
without `egressPresets` gets this list; one created with `egressPresets`
must name only presets from the list, or the request is refused.
Required presets also apply to children. See
[Agent egress presets](../../admin/network.md#agent-egress-presets).

## Fleet settings

Admins configure the AgentHive access capability on the Harness page
under **Capabilities → AgentHive access → Fleet settings**:

- **Max children limit**: the hard cap on concurrent children per parent
- **Default max children**: the default per-agent limit (must be between
  1 and the max limit)
- **Finished child TTL**: how long finished task children remain before
  cleanup (24 hours by default)
- **API URL**: the HTTPS API URL available to orchestrator agents

## See also

- [One ongoing conversation with a worker](../../examples/permanent-workers.md#one-ongoing-conversation)
- [An orchestrator that delegates issues](../../examples/orchestrator.md)
- [The security model](../../concepts/security-model.md#agents-that-create-agents):
  orchestrator agents
- [The security reference](../../reference/security.md#instance-api-keys):
  instance-scoped API keys
- [Local coding agent guide](../local-coding-agent.md): the in-cluster
  counterpart, using a personal API key from a coding agent on your own machine

Child-agent creates also follow the owning user's agent quota. If the quota
is full, the create request includes the quota explanation. See the
[API guide](../../api/guides/working-with-agents.md#check-and-create-an-instance)
for response details.
