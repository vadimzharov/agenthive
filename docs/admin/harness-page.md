# The Harness page

The **Harness** page (admins only) is where you decide what agents can be
given: agent definitions, the capability catalog, toolbox images, and custom
skills.
[The harness](../concepts/harness.md) explains the model behind it.

Use **Ask helper** in the page header for help with the open Harness tab or
capability.

![Harness — Capabilities catalog](../images/harness.png)

The page has four tabs: **Agents**, **Capabilities**, **Toolbox**, and **Skills**.

## Agent definitions

![Harness — Agents tab with the Claude Code definition open](../images/harness-agents.png)

The **Agents** tab lists the built-in and custom agent definitions, their
validation status, edit or version-pin status, and the number of agents using
each definition. Select a definition to edit its YAML. Use **Validate** to
check its fields before **Save**. **Validate** also test-renders a persistent
and a task agent from the draft definition, catching template errors (such as
a reference to a missing value) before they reach a real pod. Render errors
appear as `render.persistent` or `render.task` diagnostics naming the file
path or environment variable; **Save** is refused until they are fixed.
Unsaved edits are protected when you select another definition, and the editor
reports YAML syntax errors and server-side field errors below the text area.

Definitions can include images, packages, and commands. Those run in every
agent pod that uses the definition, so review the YAML before saving it.
Definitions can also deliver files: `overlay` mounts a read-only file,
`seed` copies it only when the target is missing, and `replace` copies it
on every start. Seeded edits persist only when the target is on persistent
storage, such as the definition's config or data path or `/workspace`.
Custom definitions can be removed when no agents use them; if agents still
refer to one, the page lists those agents in the delete error. Built-in
definitions show their baseline for comparison and can be reset. A version-only
pin can be cleared with **Use built-in version**.

Edited and version-pin status refreshes when a definition is saved or reset.
Changes made directly to the AgentDefinition resource are reflected after its
controller reconciles. Fleet resource defaults are managed separately on
**Settings → Agent defaults → Agent resources** and do not mark a definition as edited.

For npm-based definitions, this view also shows an active agent image
override and provides **Remove** to clear it. An override uses a
digest-pinned image built on the Images page; it replaces npm installation
at agent startup while keeping the definition's setup and other behavior.
The displayed warning identifies when the image's recorded CLI version
differs from the current definition pin.

![Harness agent definition with a digest-pinned image override](../images/harness-image-override.png)

If an edited built-in definition becomes invalid, agents using it render from
the shipped built-in definition, and the **Agents** tab shows the validation
reason. An invalid custom definition cannot render its agents and is omitted
from the Create dialog picker until it is fixed.

## Capabilities catalog

The core **AgentHive access** capability lets an agent create task or
persistent child agents using a scoped API key. It requires **Toolbox** and
is unavailable when authentication mode is `none`. Its **Max concurrent
children** setting is capped by the fleet's **Max children limit**. Fleet
settings also control the default limit, how long finished task children
remain (24 hours by default), and the HTTPS API URL available to orchestrator
agents. The built-in **AgentHive access** skill describes how the agent uses
its key; administrators can review or edit it in the **Skill** tab.

![AgentHive access — Fleet settings tab](../images/access-harness-fleet.png)

![AgentHive access — Skill tab](../images/access-harness-skill.png)

The **Capabilities** tab shows the capability catalog: a search bar, tier
and source filters, a **Needs attention** toggle with a count, and a **Namespace defaults**
button. **New capability** is disabled for now: custom
capabilities aren't available yet.

Capabilities are grouped by category (DEV TOOLS, BUILD & SHIP, COLLABORATION, …). Each
row shows the capability's hex label, display name, tier and source chips,
summary, "Used by N agents", a status pill (Valid, Not In Use, Edited,
Newer built-in, Invalid), and a chevron to open the detail view.

### Capability detail

![Browser — Overview tab](../images/harness-capability-overview.png)

Click a capability to open its detail page. The header shows the hex,
display name, summary, and tier/source/status pills. The "Capabilities
list" breadcrumb goes back to the catalog. The tabs:

- **Overview**: About (description), What owners set (per-agent settings),
  and Facts (ID, category, tier, source, hive label, agent types, modes,
  requires, sidecars, pod security, surfaces, skill, used by).
- **Fleet settings**: image repository/tag, resources, hive label, and
  capability-specific settings. They apply fleet-wide, when agents are next
  created or updated. See below for Docker build.
  When a value is overridden, use **Reset to default** to remove the stored
  value and return to the capability definition's default. The image reset
  restores repository, tag, and pull credential together.
  Each built-in capability's guide explains its fleet settings:
  [Toolbox](../use/capabilities/toolbox.md),
  [Terminal](../use/capabilities/terminal.md),
  [Browser](../use/capabilities/browser.md),
  [Browser (headless)](../use/capabilities/browser-headless.md),
  [code-server IDE](../use/capabilities/code-server.md),
  [Web share](../use/capabilities/web-share.md),
  [Docker build](../use/capabilities/docker-build.md),
  [Container registry](../use/capabilities/container-registry.md),
  [Kubernetes sandbox](../use/capabilities/k8s-sandbox.md),
  [Kubernetes awareness](../use/capabilities/k8s-awareness.md),
  [AgentHive access](../use/capabilities/agenthive-access.md),
  [AgentHive docs](../use/capabilities/agenthive-docs.md), and
  [Telegram](../use/capabilities/telegram.md).
- **Skill**: the capability's built-in SKILL.md: name, description, and
  body (Markdown). Editing a core skill marks it **Edited**; choose
  **Revert to built-in** to restore the bundled text. After an upgrade,
  **Newer built-in available** marks edited skills whose bundled version
  changed. Review **Show differences**, then re-edit or revert the skill.
  Editing the skill tab on an extension marks its definition as Edited.
- **Agents**: the agents using this capability.

  ![AgentHive access — Agents tab, listing the one agent that uses it](../images/access-harness-agents.png)
- **Definition** (extensions only): the full capability definition editor;
  see [Definition tab](#definition-tab-extensions).

![Fleet settings tab](../images/harness-capability-fleet.png)

![Skill tab](../images/harness-capability-skill.png)

#### Docker build isolation {#buildkit-isolation}

For **Docker build**, the fleet settings include the buildkitd isolation
mode. Changing it marks every agent with Docker build **Update available**;
run Update (or Update all) to apply it. The modes:

- **rootless** (recommended): UID 1000, non-privileged, no `hostPID`. A
  **Pod user namespace** toggle (on by default) sets `hostUsers: false`
  with subuid/subgid mapping; it needs Kubernetes 1.33 or later and runtime
  support. Turn it off if buildkitd pods fail with a user-namespace error.
- **kata**: runs buildkitd in a lightweight VM. It needs a RuntimeClass on
  the cluster, picked from a list. The container is privileged inside the
  VM, but the VM isolates it from the node.
- **privileged** (escape hatch): a red warning says anyone controlling an
  agent's builds can gain root on the node.

See the [security reference](../reference/security.md#per-component-privilege-table)
for what each mode runs with. The **Kubernetes sandbox** keeps its quota and auto-delete
setting in its fleet settings too. The **Telegram** capability has a
**Hive label** fleet setting (default `TG`, up to 6 characters).

### Definition tab (extensions)

![Container registry — Definition tab, Form mode](../images/harness-definition.png)

Extensions have a **Definition** tab with a Form / YAML toggle. Form mode
shows collapsible sections: Basics (displayName, shortName, category,
hiveLabel, summary, description) and structured sections (requires,
compatibility, settings, fleetSettings, secrets, chart, namespace, agent)
each edited as JSON. YAML mode shows the full definition as editable YAML.
Both modes edit the same draft.

The **Dry run** section runs server-side validation and shows the result.
**Save definition** persists the changes.

![Edited definition — banner with View diff and Reset](../images/harness-definition-edited.png)

When an extension's definition has been edited, an "Edited" pill appears
in the header and a banner reads "This definition has been edited from the
built-in." with **View diff** and **Reset to built-in** buttons.

![Built-in vs. your version diff dialog](../images/harness-definition-diff.png)

**View diff** opens the "Built-in vs. your version" dialog: red lines are
your changes (lost on reset), green lines come from the new built-in.
**Reset to built-in** replaces the definition with the built-in version
after confirmation, marking affected agents as "Update available."

Additional status banners:
- **Newer built-in available** (amber): the built-in was updated but your
  edits were kept. Shows View diff and Reset to built-in.
- **Invalid definition** (red): validation failed. Shows "Open definition"
  to jump to the Definition tab.

Status pills in the catalog follow the same priority: Invalid > Newer
built-in > Edited > Not in use > Valid. The "Needs attention" filter shows
only extensions with Invalid or Newer built-in status.

### Namespace defaults

![Namespace defaults dialog](../images/harness-namespace-defaults.png)

The **Namespace defaults** button opens a dialog with
ResourceQuota fields (Pods, CPU requests, Memory requests, Memory limits,
Storage, PVCs) and LimitRange fields (Default CPU request, Default memory
request, Default memory limit). Leave a field empty to use the built-in value,
shown as its placeholder. Fixed constraints are noted: PSA baseline at most,
default-deny NetworkPolicy, no LoadBalancer or NodePort Services. The
dialog shows how many namespaces and capabilities are affected, and that
the Kubernetes sandbox uses its own settings. The footer says "Changing
these marks the affected agents Update available."

## Toolbox

![Toolbox tab with the Developer, Minimal and Kubernetes images and the tools each provides](../images/harness-toolbox.png)

The **Toolbox** tab shows one row per agent-tools image: Name,
Image (repository and tag), Description (shown to owners), **Tools provided**,
Used by, Default, and actions. Select the **Used by** count to see the agents
using that image, including each agent's owner and status. Images still used
by agents after their catalog entry is removed appear below the catalog as
**not in catalog** rows. The image
reference and long descriptions or tool lists are truncated in the row; hover
over them to see the full value. A key icon marks an image with a pull credential.
Choose **Edit** to change an image or **Add image** to create one. Both open a
dialog with the image fields, and **Save** applies the change immediately. The
dialog also shows how many agents follow that entry. Renaming an entry keeps
its followers. Deletion is disabled while any agent follows the entry; switch
those agents to another image or pin their current version first. Editing a
followed image makes **Update available** appear for its agents. They keep
their current image until updated.
shipped entries are **Developer**, **Minimal**, and **Kubernetes**. A new
install starts with all three and **Developer** as the default. An existing
install gets **Minimal** and **Kubernetes** added once; its current default
and entries are kept. If an admin deletes a shipped entry, AgentHive does
not add it again on a later start.

**Tools provided** is a comma or newline separated list of command names.
AgentHive uses it to check whether a toolbox can support an agent's selected
capabilities. Leave the list empty to skip these checks for that entry, as
with older custom entries that don't declare their commands. Changes to the
default save immediately. Deleting an image asks for confirmation and saves
the remaining list at once. The default row is what new agents get; the New
Instance dialog can pick another on the Toolbox row's **Configure**. Your own toolbox image only needs the
`/opt/agent-tools` layout (see the [Images page](images.md) for how to build
one). A toolbox catalog entry for a private registry image needs a pull
credential. Use a pull-only registry account: AgentHive copies that
credential into every agent namespace that uses the image. The build target's
push credential is separate. See
[Credentials](../use/credentials.md#credentials) for registry credential
management.

When the catalog changes in another tab or by another admin while you have
the page open, a save shows "The toolbox catalog was changed in the
meantime. Check the updated list and try again." The page reloads the
current catalog and you can retry the change.

Select a **Used by** count to open **Move agents to another toolbox image**,
where you select agents and move them to a catalog image in one action. Task-mode, provisioning and
deleting agents are disabled in the list. A move re-renders each selected
agent, so waiting chart and Harness settings changes are applied too. Leave
**Restart now** off to keep the running agent available; it shows **Restart
pending** and gets the new toolbox after a later restart. Restarting ends the
agent's live terminal session. Agents that are stopped receive the image
change but stay stopped. If an image's repository or tag changes, the page
offers to move pinned agents that still use the previous image. Agents
following it show **Update available** instead. Changing the default only
affects new agents. Each agent's result is shown as the move runs, and you can stop after
the current agent finishes.

![Move dialog with three selected agents, an opencode 2.x warning for one of them, and the target image](../images/harness-toolbox-move.png)

When the move also takes an agent from opencode 1.x to 2.x, the dialog names
the agent and suggests a backup first. See
[OpenCode 2.x and session backups](upgrade-notes.md#v0100-opencode).

Below the table, **Agent runtime** sets the image every agent pod runs
from (tini, tmux, ttyd, and the CLIs), toolbox or not, and the label of
the Hive map's TOOLS hex. A new runtime image reaches an instance when it's
next created or edited. Its **Pull credential** field works the same way.

For image-based agent definitions, the editor also has **Extra PATH entries**
for CLI directories outside standard locations. See
[Create your own agent](create-your-own-agent.md#start-from-a-built-in-definition)
for the field's behavior and validation rules.

The **Pull credential** field is also available for capability images in fleet
settings and for extension images. The picker lists registry credentials
owned by an admin: your own when you are an admin, credentials created while
authentication was off (with no owner), and credentials whose owner is an
admin in the configured admin-user list. A credential owned by a regular user
is never listed, even when shared. In proxy mode, an admin recognized only
through group membership can use their own credential, but another group
admin’s credential cannot be resolved from its stored owner.

Changing a pull credential marks affected agents **Update available**; update
them to apply the image setting. Regular users cannot set pull credentials on
their own agents. Attempts through the API are rejected with `400`; admins set
them on this page or in an agent definition.

![Toolbox catalog entry with the Pull credential picker](../images/harness-toolbox-pull-credential.png)

## Skills

The **Skills** tab manages custom skills: user-defined SKILL.md files
attachable to individual instances. Each skill has a name, description,
body (Markdown), and optional "Show on the Hive view" with a label (up to
6 characters). The **Used by** column lists agents the skill is attached
to. While it's attached anywhere, its delete button is disabled (hover it to
see why): detach it from those agents first. Changing the Hive view settings
doesn't restart any agent.

Editing a custom skill marks agents that use it with a **Skills outdated**
badge. The badge links to the update dialog, where you can review the
skill-content diff and apply the library version. Editing skill content does
not set **Restart pending** for Claude Code and opencode, which reload skill
files automatically. **Codex requires a restart** to pick up skill content
changes. Adding or removing a skill from an agent still requires a restart
for all agent types.

The built-in skills that come with a capability aren't on this tab: edit one
on that capability's **Skill** tab.
