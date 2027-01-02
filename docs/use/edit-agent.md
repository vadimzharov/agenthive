# Edit an agent

You can change most of a persistent agent's setup after you create it: add a
capability, attach another credential, or give it more memory. Click **Edit** in
the [Agents table](agents.md#row-actions) or on the
[agent's page](agent-page.md#the-page-header). It opens the same dialog you
created the agent with, filled in with its current settings.

Task agents can't be edited. [Re-run](tasks.md#re-run) one, or create a new one.

Use **Ask helper** in the dialog header to ask about the step you are on. Your
form stays open while you read the answer.

On an agent's page, **Ask helper** can explain what you can change and when it
takes effect. Capability and skill changes usually need a restart; network
preset changes apply right away. Changing whether the agent uses the egress
proxy or changing its **Skip the proxy for** names needs a restart. Until then,
it keeps its current network access. You can't
edit a restored agent that is **On hold**: an administrator has to resolve the
restore issue first. The tooltip of **On hold** gives the reason, and until
then you can only delete the agent.

For an external Terminal or Browser URL, **Protected by** lets you switch
between **AgentHive sign-in** and **Password**. Scripts need Password mode.

## What you can change {#what-you-can-change}

| Setting | Can you change it? | When it applies |
|---|---|---|
| Name, agent type, mode | No | |
| Repositories | No. Clone more yourself from the agent's terminal. | |
| Saved config it started from | No | |
| Tags | Yes | Right away |
| Labels, if enabled by an admin | Yes | After a restart |
| Volume retention, deletion protection | Yes | Right away |
| Network presets | Yes | Right away; proxy use and skipped names apply after a restart |
| Capabilities | Yes | Usually after a restart |
| External URL protection | Yes | Right away; code-server after a restart |
| Skills you add or remove | Yes | After a restart |
| Credentials, environment variables, files | Yes | After a restart |
| Runtime class, agent image, resources, read-only root filesystem | Yes | After a restart |
| Toolbox image | Yes | Following the catalog makes later image changes available through **Update**; **Pin this exact version** keeps the current version |
| Storage | You can make volumes larger, not smaller | Some storage systems need a restart to finish |
| Home folder size | Yes, both ways | After a restart |
| Folders to keep | Yes | After a restart; adding a folder starts it empty (copy what you need to `/workspace` first) |
| LLM gateway | Yes for Claude Code, Codex and pi. For opencode, edit `opencode.json` in its terminal instead. | After a restart |

An admin can [limit some of these](../admin/users-and-access.md#field-gating-for-non-admin-users)
for non-admin users. [All agent options](../reference/agent-options.md) explains
each setting.

If you remove every network preset, the agent keeps only the connections its own
features need and any presets marked **Required**.

When the egress proxy is available, the **Network** step also shows whether the
agent uses it and its **Skip the proxy for** names. A model warning can offer
**Add preset** or **Add name**; you can still save while the warning is shown.

The Toolbox card shows whether the agent follows its Harness catalog image or
is pinned to the exact version. A catalog image you select becomes the
followed image. Use **Pin this exact version** to keep the currently rendered
repository and tag, including when the catalog entry changes later.

## Save and restart {#edit-mode}

![Edit dialog on the Review step: name locked, Pending changes, Save](../images/edit-review-diff.png)

1. Make your changes. Steps with changes get a blue dot, and **Review** lists
   them under **Pending changes**.
2. Click **Save**. The dialog shows each step as AgentHive applies it, and closes
   when it's done. You can also choose **Close, keep applying in background**.
3. If the agent shows **Restart pending**, restart it when it suits you.

**Saving never interrupts a working agent.** Its terminal session keeps going
with the old settings until you restart it. Restarting ends that session, but
keeps your files. See [Restart pending](agents.md#restart-pending). If the agent
never managed to start, AgentHive restarts it for you with the fixed settings.

Custom **Labels** are separate from Tags. They appear under **Advanced** when
an admin enables them, and apply to the agent pod at its next restart. A task
agent uses the new labels on its next run.

There is one exception: changing Docker build or Container registry settings can
restart that service right away, which stops a build that's running.

**If applying fails**, the dialog stays open with the error. Your change is
saved, the agent shows **Degraded**, and AgentHive keeps retrying. Fix the
problem in the dialog and save again.

## Missing credentials and skills {#missing-credentials-and-skills}

![Edit dialog with a missing credential](../images/edit-missing-reference.png)

A credential or custom skill that's attached to an agent can't normally be
deleted from the UI, but it can disappear if it was deleted outside
AgentHive. A credential can also become unavailable to you when an admin
stops sharing it. The running agent keeps working because its pod has its
own copy.

When an admin edits another user's agent, the owner's personal credentials
remain available there and aren't marked as no longer shared.

When you open **Edit** on such an agent, each missing item is a red row,
with **Remove**, where you'd normally see it:

- an environment credential under **Credentials → Environment secrets**:
  a deleted credential says **Deleted. Remove it to save.**; one no longer
  shared with you says **No longer shared with you. It stays attached; remove
  it to detach.** The row shows its ID if its name is unavailable;
- a file credential under **Credentials → Files** shows the same deleted or
  no-longer-shared message;
- a registry credential under **Capabilities → Docker build → Configure**;
- a custom skill under **Skills**: "This skill no longer exists in the
  library.";
- a missing SSH key as a red line under the **SSH deploy key** list: pick
  another key or none. An SSH key that's only no longer shared with you
  stays attached, with the same "No longer shared with you" note, and
  doesn't block saving.

The step's tab gets a red dot and the footer says which step to fix. A
deleted credential blocks **Save** until you remove it. A credential that's
only no longer shared stays attached and doesn't block saving; remove it to
detach it. Missing custom skills and deleted SSH keys still need to be removed or
replaced before saving. See [Credentials](credentials.md#credentials-in-multi-user-mode).
