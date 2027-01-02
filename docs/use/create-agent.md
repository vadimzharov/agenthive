# Create an agent

To create an agent, open **Agents**, click **New instance**, and choose which
agent to run, which repositories it works on, and which tools and credentials
it gets. The only thing you must fill in is a name, and for a task, its
instructions.

This page goes through the dialog step by step. For the details of a single
setting, see [All agent options](../reference/agent-options.md).

Use **Ask helper** in the dialog header to ask about the step you are on. It
opens beside the form on a wide screen and covers the form on a phone without
clearing your choices.

**First time?** [Your first agent](../get-started/first-agent.md) is a shorter
walkthrough with one complete example.

## Before you start

If the agent will work on your code, add the repository and an SSH key for it
first. [Before you create an agent](index.md#before-you-create-an-agent) shows
what to set up, once, for all your agents.

There are two shortcuts that skip most of the dialog:

- **From template**: start from a saved setup and fill in only what it leaves
  open. See [Create an agent from a template](templates.md#create-an-agent-from-a-template).
- **From backup file**: bring back an agent from a backup. See
  [Create an agent from a backup file](agent-page.md#create-from-a-backup-file).

## Find your way around the dialog {#the-create-dialog}

![The New instance dialog, open on the Agent step](../images/new-instance.png)

Type the agent's name at the top. The tabs below it are the steps. **Create**
works from every step, so you can stop as soon as you have what you need.

A dot on a tab tells you something about that step: red means it must be fixed,
and amber is a warning you can ignore. The preview on the right shows the
agent and its capabilities as you add them.

If a field is locked or missing, an admin may have limited it for non-admin
users. See
[Field gating](../admin/users-and-access.md#field-gating-for-non-admin-users).

## Step 1: Agent {#step-1-agent}

**Name.** Use lowercase letters, digits and hyphens. You can't change it later.

**Agent.** Pick opencode, Claude Code, Codex CLI or pi. If your admin added
others, they're under **More**. See
[Agent type](../reference/agent-options.md#agent-type).

For opencode, **Protected by** under **Advanced → Exposure** chooses Password
or AgentHive sign-in for its web UI URL. Scripts and `opencode attach` from
outside the cluster need Password mode. **Protection for new URLs** sets the
default for this address.

### Persistent or task? {#mode}

- **Persistent** keeps running until you stop or delete it. You work with it in
  its terminal, and can queue [tasks](tasks.md#tasks-on-persistent-agents) on
  it. Choose this if you're not sure.
- **Task** runs the instructions you give it once, for example `Run the test
  suite and summarize failures.`, and keeps the output. You can re-run it, but
  you can't edit it or talk to it while it works. See
  [How a task agent differs](tasks.md#how-a-task-agent-differs).

You can't switch between them later.

### How the agent reaches its model

Choose one:

- **Your own subscription.** Leave **LLM gateway** at **None**, and sign in from
  the agent's terminal after it starts. To skip signing in next time, save that
  agent's config and pick it here under **Start from a saved config**. This works
  for Claude Code, Codex and pi. A task agent can't stop and ask you to sign in,
  so give it a saved config or a key.
- **A gateway**, such as LiteLLM. Pick it under **LLM gateway**, then attach its
  key in [Step 5](#step-5-credentials).
- **A provider API key.** Leave **LLM gateway** at **None** and attach the key in
  [Step 5](#step-5-credentials).

See [LLM gateway](../reference/agent-options.md#llm-gateway) and
[Start from a saved config](../reference/agent-options.md#restore-from-saved-config).

### Advanced

Everything under **Advanced** has a default, and most agents never need it. Open
it when you want to:

| To | Use |
|---|---|
| Group agents so they're easy to filter | [Tags](../reference/agent-options.md#tags) |
| Add labels for Kubernetes selectors and policy rules | **Labels**, if an admin enabled custom pod labels |
| Give the agent more disk, memory or CPU | [Storage](../reference/agent-options.md#storage), [Resources](../reference/agent-options.md#resources) |
| Set the home folder size (temporary home directory) | [Storage: home folder size](../reference/agent-options.md#storage-home-folder-size) |
| Choose folders in the home directory that survive a restart | [Folders to keep](../reference/agent-options.md#folders-to-keep) |
| Keep its volumes after you delete it | [Volume retention](../reference/agent-options.md#volume-retention) |
| Isolate it more strongly, with gVisor or Kata Containers | [Runtime class](../reference/agent-options.md#runtime-class) |
| Change opencode's own configuration | [opencode.json](../reference/agent-options.md#opencode-json) |

[All agent options](../reference/agent-options.md) has the rest.

**Labels** are separate from Tags: Tags filter agents in AgentHive; custom
labels are added to the agent's pod. Saving them changes the pod template, so
a persistent agent shows **Restart pending** until its next restart. For a
task agent, the next run gets the labels.

## Step 2: Repositories {#step-2-repositories}

![One repository added](../images/new-instance-repositories.png)

Click **Add repository** and pick from your saved
[repositories](credentials.md#repositories), or type a URL under **Add by SSH
URL**. Leave the branch empty to use the repository's default branch.

- **One repository** goes straight into `/workspace`. **Two or more** each get
  their own folder, `/workspace/<repo-name>`.
- **Use an SSH URL**, such as `git@github.com:org/repo.git`. HTTPS URLs don't
  work.
- **The agent needs an SSH key** for the repository. Pick it in
  [Step 5](#step-5-credentials).

**Add every repository now.** AgentHive clones them once, when it creates the
agent, and you can't add more later in the dialog. See
[Repositories](../reference/agent-options.md#repositories) for all the rules.

## Step 3: Capabilities {#step-3-capabilities}

![The Capabilities step with three capabilities added](../images/new-instance-capabilities.png)

Capabilities are what the agent can do beyond chatting and editing files. Click
**Add capability** to add one, and **Configure** on its row to change its
settings. When a capability needs environment credential keys, its row names
them and links to a setup guide when one is available.

The **Toolbox** is on by default. It holds `git`, `ssh` and other command-line
tools, and many capabilities need it, so keep it unless the agent should only
chat and edit files.

When you create an agent, its toolbox follows the selected Harness catalog
image, or the current default when you leave the selection unchanged. To keep
one exact version, choose **Pin this exact version** in the Toolbox image
card. Following an image means a later catalog update appears as **Update
available**; it does not change a running agent until you update it.

| If you want the agent to | Add |
|---|---|
| Open web pages and check its own work | [Browser](capabilities/browser.md) |
| Deploy and test on the cluster | [Kubernetes sandbox](capabilities/k8s-sandbox.md) |
| Build container images | [Docker build](capabilities/docker-build.md) |
| Show you reports and files by link | [Web share](capabilities/web-share.md) |
| Work next to you in an editor | [code-server IDE](capabilities/code-server.md) |
| Start and manage other agents | [AgentHive access](capabilities/agenthive-access.md) |

When **Kubernetes sandbox** is added, the **Sandbox permission sets** picker
appears below the capability list. Select any sets your admin has created; each
shows its rules in a table. They grant additional access inside this agent's
sandbox. The **Review** step lists the selected sets.

On a persistent agent you can add and remove capabilities later. See
[all capabilities](capabilities/index.md).

For an external Terminal or Browser URL, choose **Protected by** next to the
host: **AgentHive sign-in** or **Password**. AgentHive sign-in needs a user
session and access to the agent. Scripts need Password mode.

## Step 4: Skills {#step-4-skills}

![Skills step with two skills from the library added](../images/new-instance-skills.png)

Skills are instructions the agent reads when it starts. Capabilities bring their
own, for example how to use the browser. **Add skill** adds one from the library
your admin manages. You can leave this step empty.

A skill can change what the agent does with the access it has, so review it
before you add it. See [Skills](../reference/agent-options.md#skills).

## Step 5: Credentials {#step-5-credentials}

![Credentials step with an SSH deploy key and environment secrets](../images/new-instance-credentials.png)

Attach only the [credentials](credentials.md) this agent needs:

- **SSH deploy key**: to clone repositories, and to push if the key allows it.
- **Environment secrets**: keys and tokens the agent reads as variables. For its
  model, attach the key you need:

    | Agent | Through a gateway | Straight to the provider |
    |---|---|---|
    | Claude Code | `ANTHROPIC_API_KEY` | `ANTHROPIC_API_KEY` |
    | Codex CLI | `LLM_API_KEY` | `CODEX_API_KEY` |
    | opencode, pi | `LLM_API_KEY` | the variable your provider uses |

- **Files**: a configuration file for a tool, such as a kubeconfig.

Put settings that aren't secret, such as `LOG_LEVEL`, under **Environment
variables**. Anyone who can see the agent can see those.

See [Credentials](../reference/agent-options.md#credentials) for limits and
details.

## Network, if you see that step {#network-step}

You see this step if your admin restricts where agents can connect, or offers
the [egress proxy](../admin/network.md#egress-proxy).

![Network step with the egress proxy turned on, the names that skip it, and two presets marked Around the proxy](../images/new-instance-proxy.png)

**Use the egress proxy** sends the agent's web traffic, Git and Docker builds
through AgentHive's proxy. The agent can still reach any public host, but no
private addresses. Your admin decides how a new agent starts: with the proxy on
or off, or always on. Agents that this agent creates use the proxy too.

**Egress presets** open more destinations, such as your Git host. Presets that
your admin requires are always on. Without the proxy, the built-in **Internet
only** preset opens the public internet, but not private addresses or the cloud
metadata service; without any preset, the agent keeps only the connections its
own features need. With the proxy, a preset is an exception that goes around
it. Leave **Internet only** out then, or the agent can bypass the proxy.

**Skip the proxy for** lists host names the agent connects to directly, for
example an internal Git host. Each name also needs a preset that opens it.

If the step says that the agent couldn't reach its model, choose **Add preset**
or **Add name**. You can create the agent anyway.

Only admins can create presets; ask one if a preset you need is missing. See
[Network](../reference/agent-options.md#network) for every option.

## Step 6: Review {#step-6-review}

![Review step with one row for each area](../images/new-instance-review.png)

Check the summary, including **Sandbox permissions**, use **Edit →** to go back
to a step, and click **Create**. When editing an agent, changes to the selected
sets also appear in the pending changes list.

After you click **Create**, the agent shows **Provisioning**, then **Running**
when it's ready. See [After you click Create](#after-creating).

## After you click Create {#after-creating}

The dialog closes and the agent appears on the **Agents** page as
**Provisioning** while AgentHive sets up its environment and clones the
repositories. A persistent agent changes to **Running** when it's ready. A task
agent runs and ends as **Succeeded** or **Failed**. See
[Phase badge](agents.md#phase-badge) for every phase.

Next: [work with the agent](agent-page.md).

## If it doesn't work

### Create is disabled {#disabled-create-and-save}

A step has a red dot. The footer names the first step to fix, and clicking the
name takes you there. Hover over the button to see the reason.

Some problems show up only after you click **Create**: a missing name, or a name
you already use. The dialog stays open so you can fix them.

### You've reached your agent quota

If your admin set a limit, the footer shows how many agents you have, as
**N / M agents**. At the limit, creating another one fails, and the dialog stays
open with everything you filled in. Delete an agent you no longer need, or ask an
admin for a higher [quota](../admin/settings.md#agent-quota).

### The agent shows Failed

Open the agent's [**Status** tab](agent-page.md#status). It shows which step
failed and why. For a repository that couldn't be cloned, you see git's own error
and a hint. The usual causes are an SSH key the git host doesn't accept, a
repository that doesn't exist or that the key can't read, or a missing branch.

Click **Edit & retry** to fix the cause, or **Delete** to start over. AgentHive
keeps retrying in the meantime. See
[Troubleshooting](../reference/troubleshooting.md) for more.
