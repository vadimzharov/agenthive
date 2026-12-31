# Settings

The **Settings** page (admins only) holds fleet-wide settings, in groups.
The sub-navigation on the left lists them under **Configure** (Agent
defaults, Storage, Hostnames and routing, Agent policies, Users and access,
Sandbox permissions, Ask helper, Chat) and **Operate** (Backup and restore, Cluster
status). Each group has its own
address, such as `/settings/users`; `/settings` alone opens Agent defaults.

**Each card saves on its own.** Editing a setting shows **Cancel** and
**Save** at the bottom of its card, with an amber border and a dot next to
the group in the sub-navigation. **Save** stores that card only; **Cancel**
puts back the saved values. With unsaved edits, switching group, opening
another page or closing the tab asks first. On/off settings are switches.

Changes to defaults affect new agents. Routing, capability images and node
scheduling reach an existing agent on its next edit or update.

## Agent defaults

![Agent defaults settings](../images/settings-defaults.png)

What a new agent gets when the create form leaves a field blank.

- **Agent images**: the default image repository and tag for each agent
  type, used when the create form's image fields are blank. Agents already
  created keep their images.
- **Agent resources**: fleet defaults for each agent definition: CPU
  request, memory request, CPU limit and memory limit, each on its own.
  Empty values fall through to the definition's values. A deleted
  definition with saved resources stays listed until an admin selects
  **Remove**, which takes effect right away.
- **LLM gateway endpoints**: named LLM gateways (LiteLLM or any
  OpenAI/Anthropic-compatible proxy) the create form offers in a drop-down,
  with a base URL and a list of models (Claude Code uses the first). The
  API key isn't stored here: each agent gets it from an attached env
  credential.
- **Task handoff size**: the largest Markdown handoff a task agent can
  return, for tasks started afterward: 8 KiB (the default) or 16 KiB. An
  oversized handoff is marked invalid and its body is not shown.

## Storage

![Storage settings](../images/settings-storage.png)

Volumes for new agents. Existing agents keep their StorageClass and sizes,
because Kubernetes doesn't change them on a running volume.

- **StorageClass**: used for every persistent volume of a new agent:
  config, data, workspace and capability volumes. **— cluster default —**
  leaves the choice to the cluster.
- **Default volume sizes**: the **Config**, **Data**, **Workspace** and
  **Home folder** sizes new agents get when the create form leaves them
  empty (10Gi, 40Gi, 40Gi and 10Gi out of the box), and the **Temporary
  workspace** size for task agents that use an emptyDir workspace (10Gi).
  Values are Kubernetes quantities, such as `10Gi`. **Home folder** is the
  limit of the agent's [temporary home folder](../reference/storage.md#home-folder).
  Unlike the volume sizes, a new value also reaches existing agents without
  their own home folder size, at their next **Update** and **Restart**.

## Hostnames and routing

![Hostname and routing settings](../images/settings-routing.png)

How an agent's web UI, terminal and capability URLs are published. Fleet
ingress, agent egress and egress presets are on the **Network** page; see
[Network isolation](network.md).

- **Domain**: generated hostnames are `hive-<id>-<surface>.<domain>`, for
  example `hive-<id>-ui.<domain>` for opencode's web UI. Leave it blank to
  type hostnames by hand. **Public hostname by default**: when on, new
  agents get a generated hostname unless the create form turns it off; when
  off, the create form chooses which surfaces get one.
- **Protection for new URLs**: the default for new Terminal, Browser, and
  supported capability addresses: **AgentHive sign-in** or **Password**. It does not change
  existing agents. When sign-in cannot work, the create and edit dialogs use
  Password and show the reason.
- **Agent routes**: the **Route type**, Gateway API HTTPRoute or Ingress.
  For HTTPRoute, the **Gateway parentRefs** every agent's route attaches to
  (at least one); for Ingress, the **Ingress class** (blank keeps the
  chart's `nginx`). Under **Advanced**, labels and annotations added to
  every route; for Ingress, annotations merge with the chart's defaults
  and the same key overrides. A change applies to new agents, and to
  existing agents on their next update: switching the type then swaps
  their HTTPRoutes for Ingresses, or back.

## Agent policies

![Agent policy settings](../images/settings-policy.png)

What non-admins may set on their own agents. Admins can always set
everything. With `auth.mode: none` everyone is an admin, so these have no
effect.

### What users may set

Switches for **Hostname overrides**, **BuildKit** and **Kubernetes
sandbox**, all off by default: non-admins then use the defaults and can
only turn BuildKit or the sandbox off on an agent that has it. **Runtime
classes** lists the classes users may pick (none ticked means only the
default), and **Default runtime class** is what new agents get when none
is picked, also an admin's. See
[Field gating](users-and-access.md#field-gating-for-non-admin-users).

### Node scheduling {#node-scheduling}

**Node selectors and tolerations** controls whether users can choose node
labels and tolerations in the agent form. It's off by default. Turning it
off doesn't restart agents: agents that still have these values show
**Update available** and keep running until someone edits or updates
them, which removes the values.

### Custom pod labels

**Allow custom labels** is off by default. Turn it on to let users add
Kubernetes labels to agent pods. Labels can affect Kubernetes selectors and
policy rules, so enable this only when users should be able to change which
rules select their pods. Turning it off leaves existing pods running; labeled
agents show **Update available**, and **Update** removes the labels from the
pod template. The pod loses them at its next restart.

## Users and access

![Users and access settings](../images/settings-users.png)

Agent limits per user, who owns what, and API key lifetimes.

### Agent quota and owners {#agent-quota}

One card with the **Default limit** and a table of every identity that
owns agents, credentials, repositories or saved configs.

**Default limit** is how many agents a user may have at once. Empty means
no limit; `0` prevents new creates. Admins are never limited, and quotas
are off with `auth.mode: none` (the table then has no **Agent limit**
column). Persistent agents count even when failed; finished task agents
and agents being deleted don't. Lowering a limit below current usage
doesn't change existing agents, but the owner's next create is rejected
until usage falls below the limit. Limits apply on the server to every
create path, including templates, child agents and webhook deliveries.
Moving ownership isn't blocked by the new owner's limit.

The table has a row per identity: **Identity** (name, subject and email;
identities nobody can sign in as under the current `auth.mode` are
marked), **Agents** (agents that count toward the limit), **Agent limit**,
**Credentials**, **Repositories** and **Saved configs**. **Agent limit**
is one of:

- **Default (n)**: the default limit applies;
- **No limit**: this identity is never limited;
- **Number**: its own limit.

A limit for an identity that owns nothing yet is a row of its own, marked
**Owns nothing yet**, with a button to remove it. **Add limit for…** takes
an identity's subject (for example `local:alice`) and a limit, for someone
not in the table yet or already in it. The row **unowned (from auth.mode:
none)** holds what was created under the `none:` pseudo-owner during an
earlier `auth.mode: none` period. It has no limit and is hidden when it
owns nothing; **Add limit for…** never suggests `none:`, since nobody signs
in as it.

The card's **Save** stores the default limit and all limits together.
**Move to…** (the arrows button on a row) is separate and takes effect
right away: it moves everything one identity owns to another, with a
preview first. It's the step after switching `auth.mode`, which gives
every user a new identity; see
[Switching auth.mode](sign-in.md#switching-authmode).

### API key lifetime

**Default (days)** is the lifetime of a new API key unless its creator
picks another; **Maximum (days)** is the longest a user may request.

## Ask helper {#ask-helper}

Select the agent that answers questions from **Ask helper**, or **Turn off** to
remove Ask helper for all users. [Set up Ask helper](ask-helper.md) explains how
to create the agent, which agents qualify, and what others can read.

## Sandbox permissions {#sandbox-permissions}

A [Kubernetes sandbox](../use/capabilities/k8s-sandbox.md) lets an agent manage
common resources, such as Deployments, Services and Ingresses. A **permission set**
adds more, for the agents you attach it to. For example, this set lets an agent
create Gateway API routes:

| Field | Value |
|---|---|
| **Name** | `gateway-routes` |
| **Description** | Create HTTPRoutes |
| **API groups** | `gateway.networking.k8s.io` |
| **Resources** | `httproutes` |
| **Verbs** | `get, list, watch, create, update, patch, delete` |

For pods, services and other core resources, write `core` as the API group. Fill in
**Resource names** to limit a rule to objects with those names.

On **Settings → Sandbox permissions**, each permission set shows its API groups,
resources, verbs and resource names in a table. The table shows `core` for the
core API group and `any` when a rule has no resource-name restriction. Admins
can create a set with **New permission set**, or use **Edit** to change one.
Enter comma-separated values in each rule row; **Add rule** adds another row.
Changes to an existing set take effect immediately, and the save message says
how many agents are affected.

![Sandbox permissions settings with two permission sets](../images/settings-sandbox-permissions.png)

To attach a set, edit the agent and select it under **Sandbox permission sets**,
below the capability list. Attaching a set, or changing one, takes effect
right away, without restarting the agent.

- **A set works only inside the agent's sandbox.** It can't give access to other
  namespaces or to cluster-wide resources, such as nodes.
- **Some rules are refused:** wildcards (`*`), the RBAC API group, and the verbs
  `bind`, `escalate` and `impersonate`.
- **A set that is in use can't be deleted.** **Delete** asks for confirmation;
  if agents still use the set, the dialog shows the server's refusal. Remove it
  from those agents first.

## Backup and restore {#backup-and-restore}

![Backup and restore settings](../images/settings-backup.png)

One encrypted file with AgentHive's configuration: settings, users,
credentials, definitions, templates, webhooks and the list of agents.
Agents' volumes aren't in it; back those up per agent.

In the **Back up** card, **Back up…** opens the **Back up AgentHive**
dialog with two options:

- **Include secret values** (on by default): credential values, password
  hashes of local users, API keys and webhook secrets. Without them,
  restored credentials need their values entered again, and local users and
  API keys don't come back. This option is disabled when `auth.mode: none`
  (everyone is an admin, so the file could be made by anyone) or when the
  chart value `backup.ui.secretValues` is `false`.
- **Include saved configs**: the files on the saved-configs volume. They can
  contain sign-ins and session history.

The passphrase is generated (with **Generate**) or typed, and must be saved
before the download proceeds. Without the passphrase the file can't be
opened. AgentHive doesn't store it. After the download, the card shows
what's in the file and any warnings from the manifest (unknown objects,
broken references).

The **Restore** card works only on a new, empty install. On a working install,
**Restore from a backup…** is unavailable, with a list of what was found.

While a restore runs, every user sees a banner with its progress, and changes to
AgentHive are refused. If it doesn't finish, a red banner lists what failed and why.
Agents keep running.

### Recovery from a lost cluster {#recovery}

[Back up and restore](backup-and-restore.md#choose-the-recovery-path) has the steps
for recovering, and for backups on a schedule.

## Cluster status

![Cluster status settings](../images/settings-status.png)

Read-only: set in the agenthive chart, shown here so you can check them.

### Internal TLS

The status of AgentHive's in-cluster HTTPS certificate, with a badge
(**Ready**, **Rotating** or **Not ready**): its mode (built-in or
cert-manager), status, transition phase, serving source, CA fingerprints,
and the publish and retire times. For the built-in source the card also
shows the CA expiry and automatic rotation date, and **Rotate CA…** starts
a CA rotation after a confirmation. When a rotation has switched the
serving certificate (phase `retiring`), **Retire old CA now…** removes the
old CA from every agent's trust bundle immediately; programs that haven't
re-read the CA file since the switch fail TLS until they reload it. The
card never shows certificate or key data. See
[In-cluster HTTPS](../reference/security.md#in-cluster-https).

### Agent metrics {#agent-metrics}

Whether metrics collection is on (**Collecting**, **Not collecting** or
**Off**), its source, interval and seven-day retention. When on, it also
shows why collection stopped if it did, the last collection and cleanup,
and the use of the metrics volume's filesystem. The card refreshes every 30
seconds. Configure collection in the AgentHive Helm chart with
`metrics.*`; see [Install](install.md). Non-admin users don't see this
status.

## Chat

**Chat history** is how long the [chat service](../use/chat.md) keeps conversations, questions, answers and notes:
1 to 3650 days, 90 by default. Older ones are deleted once an hour. Open
questions, and answers that haven't reached the agent yet, are never deleted by
age.

**Limits for conversations** apply to the messages owners send to their agents:

| Limit | Default | Meaning |
|---|---|---|
| Runs at the same time, per user | 5 | How many of one user's agents work on messages at the same time. More messages wait. |
| Runs at the same time, whole install | no limit | The same for the whole install. A user who has reached their own limit doesn't hold up others. |
| Messages per agent and hour | 60 | Further messages are refused. |
| Longest run | 60 minutes | A run that takes longer is ended. At most 1440 minutes. |

A changed limit applies to runs that start afterward.

**Messages between two agents** is the number of messages two agents of a
team can exchange before they pause. The default is 20, the range is 2 to 1000.
Messages are counted over all conversations of the two agents, in both
directions. When they reach the limit, the owner can continue them (which
resets the counter) or stop the conversation. This setting only applies when
Chat is on.

**Telegram** connects one bot for the install. Paste the token from @BotFather;
the bot connects within 2 minutes, and the card shows its name and state or the
error. The token is never shown again. **Replace token** with one of another bot,
or **Remove**, disconnects all users. See [Set up Chat](chat.md).

The group says so if chat is off (`chat.enabled` in the Helm chart) or if the
service isn't available right now. **Cluster status** shows the state of the
service and the number of open questions.

Chat history and the users' linked Telegram accounts are part of a backup only
if you select **Include chat history**. The bot's token is included only with
**Include secret values**; without it, enter the token again after a restore.
If you restore such a file where chat is off, the report says that the history
wasn't restored.
