# Credentials, repositories and saved configs

These three pages hold things you create once and attach to any number of
agents. [Use AgentHive](index.md#before-you-create-an-agent) explains which
ones you need before your first agent.

## Credentials {#credentials}

Use **Ask helper** in a credential form to ask about its kind and the message
shown on screen. Credential values are not sent.

![Credentials page](../images/credentials.png)

Credentials you create once and attach to many agents:

- **SSH deploy keys**, to clone and push repositories;
- **environment** credentials: bundles of environment variables such as
  `ANTHROPIC_API_KEY`, `LLM_API_KEY`, `GH_TOKEN`, `TELEGRAM_BOT_TOKEN`
  or `TELEGRAM_CHAT_ID`;
- **file** credentials: small files such as a kubeconfig or another config
  file a tool reads. Each file can be up to 64 KiB, and can optionally set
  an environment variable to its path in the agent;
- **registry** logins, for pushing images with the Docker build capability or pulling private images configured by an administrator.

Credential contents are never shown again after you save them. The page
shows only metadata: names, descriptions, and environment keys for environment
credentials, and file name, size, and optional environment variable for file
credentials. A restored credential whose value was not included in the backup
is marked **Needs a value**. Choose **Enter value…** and provide the missing
value before using it. If editing an agent is refused because an attached
credential needs a value, use the link in the dialog to open this page.
Descriptions are available for every kind; write one that agents using the
AgentHive access capability and people can recognize, such as
`GitHub token for worker agents: push branches, open PRs`. Descriptions can be
up to 500 characters.

**Access** and **Kind** filters above the table work together. Access narrows
the list to **All**, **Shared**, or **Personal** credentials; Kind narrows it
to **All**, **SSH**, **Env**, **File**, or **Registry**. Both choices are
remembered per user in this browser. If no credentials match both filters,
the table says so.

**Edit** replaces credential material. Every field opens empty (stored
values are never shown), and a field you leave blank keeps its stored
value. SSH key fields show what you type as plain text, so you can check a
pasted key; the registry username and password are masked while you type,
and must be replaced together. Environment bundles use key/value rows:
existing values stay hidden and unchanged until you type over them,
removing a row removes that key, and pasted `KEY=VALUE` lines split at the
first `=`.

When **creating** an env bundle, you can switch from the per-row **Fields**
view to **Bulk** mode. Bulk mode shows a text area where you enter one
`KEY=VALUE` per line. Blank lines and lines starting with `#` (comments)
are ignored. An optional leading `export ` is stripped. The first `=`
splits the key from the value; later `=` characters belong to the value.
Values wrapped in matching single or double quotes have the quotes removed.
Switching back to Fields parses the text into rows without losing anything.
Values are hidden after save and cannot be viewed again.

![The environment bundle editor with monospace key and value fields](../images/new-env-bundle.png)

Environment credentials cannot use names AgentHive sets itself, such as
`HOME` and `PATH`. If an older credential contains a reserved name, the
Credentials page flags it; agents using it cannot be edited until you remove
that key from the credential.

Some capabilities require specific environment credential keys. For example,
the [Telegram](capabilities/telegram.md) capability needs
`TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID`. The keys can come from one
credential or be split across several attached credentials. Custom environment
variables set on the agent do not count:
only keys from attached env credentials are checked. Without the required
keys, the create or edit dialog shows which keys are missing and refuses to
save.

Editing changes the stored credential only. Agents it's attached to show
**Update available**; run their Update to copy the new value in, then
restart them when they show **Restart pending**.

The **Used by** column lists the agents each credential is attached to.
While it's attached to any, **Delete** is disabled (hover it to see which
agents): detach it from each one with **Edit** first.

### Used by settings

Administrators can select registry credentials as pull credentials for images
on the [Harness page](../admin/harness-page.md). A credential referenced by a
setting cannot be deleted: the error names the setting that uses it. Remove the
reference in that setting first.

AgentHive copies a pull credential into each agent namespace that runs the
image, including build and extension namespaces where needed. The copy is a
Kubernetes Secret used by Kubernetes to pull the image. When the credential is
changed, AgentHive refreshes those copies. Use a registry account with pull-only
permission; see the [security reference](../reference/security.md#registry-pull-credentials).

File credential content is write-only. When editing one, leave its content
blank to keep the current file; add new content to replace it. In
multi-user mode, file credentials follow the same personal and shared access
rules as other credentials.

### Credentials in multi-user mode

In `auth.mode=local`, `auth.mode=oidc` and `auth.mode=proxy`, credentials are
personal by default. The table has an **Access** column (Personal / Shared);
admins also get an **Owner** column.

![Admin credentials with Owner and Access columns](../images/admin-credentials.png)

**Non-admin users** see only their own credentials plus any shared with
them. Shared credentials can't be edited; only an admin can change them.

![Non-admin credentials view](../images/alice-credentials.png)

**Sharing:** admins can share their own or unowned credentials with all
users using the **Share** button. A confirmation warns that sharing
discloses the credential's value to every user who attaches it.
**Unshare** stops other users from attaching it; agents that already have
it keep it. Their owners can still save edits while leaving that credential
attached, or remove it to detach it. Those agents still have the value, so
rotate the credential to revoke it.

When you edit an agent with an attached credential that isn't in your
list, the dialog distinguishes a deleted credential from one that's no
longer shared with you. A deleted credential blocks **Save** until removed.
A credential that's no longer shared stays attached and doesn't block
saving; remove it to detach it. The running agent keeps working meanwhile.
When an admin edits another user's agent, that user's personal credentials
are recognized as available on their own agent and don't show this note.
Those credentials stay in that agent's pickers so they can be re-added before
saving, but they aren't offered when creating another agent. Other users'
personal credentials don't appear in the admin's pickers.
See
[Missing credentials and skills](edit-agent.md#missing-credentials-and-skills).

![Edit dialog — a credential that's no longer shared with you](../images/alice-edit-unshared-credential.png)

In `auth.mode=none` there's no Owner column and no Share button.

## Repositories

![Repositories page](../images/repositories.png)

Your list of git repositories (SSH URL, display name, default branch),
which the create dialog's **Repositories** step offers. To clone a private
repository, the agent also needs an SSH deploy key that the git host
accepts; see [Step 2: Repositories](create-agent.md#step-2-repositories).

The **Used by** column lists the agents that were created with each
repository (matched by URL). Deleting a repository is always allowed and
doesn't affect those agents: each keeps its own copy of the URL and its
cloned workspace. The delete confirmation names them.

### Repositories in multi-user mode

In `auth.mode=local`, `auth.mode=oidc` and `auth.mode=proxy`, repositories
work like credentials: personal by default, with an **Access** column and,
for admins, an **Owner** column. Admins can share admin-owned or unowned
repositories with all users using **Share** / **Unshare**. Non-admin users
see their own plus shared repositories. Access keys stay in Credentials:
to clone a shared repository, a user also needs access to a matching SSH
credential.

## Saved configs {#saved-configs}

A saved config is a snapshot of an agent's config, saved with **Save
config** on a running persistent agent. Claude Code, Codex and pi snapshots
include login and session history; opencode snapshots include config files
only (such as agents, commands, plugins and themes), without login or
session history.

To use one, choose **Start from a saved config** on the first step of the
create dialog; it's restored into the new agent once, at creation. See
[Restore from a saved config](../reference/agent-options.md#restore-from-saved-config).

**Access files** opens a terminal on a temporary copy of the saved files,
so you can inspect or edit them. Then **Save changes**, **Save as** a new
saved config, or **Discard**.

### Saved configs in multi-user mode

In `auth.mode=local`, `auth.mode=oidc` and `auth.mode=proxy`, saved configs
are personal and can't be shared. Non-admin users see only their own. Admins
see all saved configs, with an **Owner** column. **Save config** always saves
as the current user, even when an admin does it from another user's agent.

![Admin saved configs with Owner column](../images/admin-saved-configs.png)

![Non-admin saved configs view](../images/alice-saved-configs.png)
