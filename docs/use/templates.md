# Templates

Templates save an agent setup so you can reuse its agent type, mode, repositories, capabilities, skills, credentials, and other create settings. A template stores references to saved credentials; it never stores their values. Agents created from a template keep their own settings if the template changes later.

## Built-in templates

AgentHive ships four built-in templates that cover common starting points. They appear in their own **Built-in** group in the template picker and on the **Templates** page, marked with a **Built-in** badge.

| Template | What it sets up | What you fill in | What it needs |
|---|---|---|---|
| **Developer** | An opencode agent for any SSH Git repository | Repository, SSH key, model access, optional tags | A toolbox image in the catalog (the default works) |
| **Orchestrator** | A Claude Code agent that can create and manage child agents | Model access, optional tags | Sign-in enabled (required by AgentHive access) |
| **K8s triage** | A Claude Code task that investigates a Kubernetes problem and proposes a fix | The problem, a kubeconfig file, model access, optional tags | The Kubernetes toolbox image and the Kubernetes awareness capability |
| **AgentHive helper** | An opencode agent that answers questions about AgentHive from the documentation served by this install | Model access | The Minimal toolbox image and the AgentHive docs capability |

Each template has open fields that the person who deploys it fills in. Open fields can be **credentials** (the deployer picks their own credentials from saved ones that match), **LLM gateway** (picks from the admin-saved endpoints), and **task instructions**, **repositories**, or **tags**. See [Open credentials and LLM gateway](#open-credentials-and-llm-gateway) below.

**Model access** is a credential with the model's API key. If the key belongs to an LLM gateway, choose that gateway too: without it, the agent sends the key to the model provider, which rejects it. For the persistent agents you can leave both empty and sign in from the agent later.

### Limit what K8s triage can do

The kubeconfig you attach decides what the **K8s triage** agent may do in the cluster. Its instructions tell it to investigate without changing anything, but that's a prompt, not a security control. Attach a kubeconfig with read-only rights, for example for a Kubernetes ServiceAccount bound to the `view` ClusterRole in the namespaces it should look at.

### Ask the AgentHive helper

Create an agent from **AgentHive helper** and ask it things like "How do I give an agent access to a private repository?" or "Which API route hides a template?". It reads the documentation of your own install and names the page it used. It can't see or change your agents, settings or credentials. See [AgentHive docs](capabilities/agenthive-docs.md).

### Duplicate to customize

Built-in templates are read-only for regular users. Click **Duplicate** to make a personal copy you can edit. The copy inherits the template's setup and open fields, and you can change everything in the normal editor.

Admins can edit a built-in template directly. After editing, it shows an **Edited** badge. If an upgrade provides a newer default, the template shows a **New default** badge. See [What an upgrade does](#what-an-upgrade-does) below.

### Admin actions

On the **Templates** page, admins can:

- **Edit** a built-in template to change its description, setup, or open fields.
- **Reset to default** to restore the built-in description, setup, and open fields. Hidden status is preserved.
- **Hide** to remove a built-in template from the picker and from users' lists. Admins still see it on the **Templates** page and can **Show** it again. A template that an orchestrator is allowed to use can't be hidden until it's removed from that list.
- Built-in templates cannot be deleted, shared, or renamed.

### What an upgrade does

An upgrade updates built-in templates that you haven't edited. An edited template stays as it is and shows **New default** so you can compare and reset it. A hidden template remains hidden after an upgrade.

### Why a built-in template might be unavailable

If a built-in template's requirements are not met, the picker shows it with an **Unavailable** badge and a reason. Common reasons:

- **Sign-in is off** (the Orchestrator template needs it because of AgentHive access).
- **A toolbox image is missing** from the catalog (the template references a named image that no entry matches).
- **A capability is not allowed** by fleet settings (for example, Kubernetes awareness is disabled).

## Browse templates

Open **Templates** in the sidebar to see built-in templates, templates you own, and templates shared with you. Admins also see other users' templates and can filter the list by owner. Search by name or description, or filter by access and agent type.

![Templates page with the four built-in templates, a personal template (go-fixer) and a shared one (image-builder) that an orchestrator uses](../images/templates-page.png)

The list shows the agent type and mode, which fields are open, and whether each template is personal, shared, or built-in. The **Used by** column lists the orchestrators allowed to create agents from the template (see [AgentHive access](capabilities/agenthive-access.md)). A template they use can't be deleted until it's removed from their list.

You can edit your own templates. Shared templates are read-only for regular users; use **Duplicate** to make a personal copy. Duplicating a template that refers to a credential or repository unavailable to you can fail, with a message explaining which reference cannot be copied. Admins can edit shared templates and share or stop sharing templates they manage.

Deleting a template does not affect agents already created from it.

**Quota.** Saving a template is allowed even when the owner is at their
per-user agent quota, but creating an agent from a template (or delivering
a webhook that targets the template) is not — the new agent would exceed
the limit.

## Create an agent from a template

On the Templates page, choose **Use**, or choose **New instance** and switch
from **Blank** to **From template**. Pick a template from the **Built-in**,
**Mine**, or **Shared by admins** groups; search narrows the list by name,
description, agent type, or mode. Templates that need a setting you cannot use
show an **Unavailable** badge with the reason, and **Create** is disabled until
an admin changes the setting or you choose **Customise…**.

![From template picker showing Built-in, Mine and Shared by admins groups](../images/templates-picker.png)

Enter an agent name and fill in the template's open fields. These can be task
instructions, one of the listed repositories (or an SSH URL, if allowed), tags,
and any open credentials or LLM gateway the template requires. The fixed part
of the setup is shown below the fields. **Change template** returns to the
picker. AgentHive checks the name and supplied values before creating the agent,
so errors leave the dialog open.

![Fill form of the Developer template with repository, tags, credentials and LLM gateway fields, and the fixed settings below](../images/templates-fill-form.png)

Choose **Customise…** to copy the template into the normal **Blank** form and
change any setting. The new agent is independent and is not marked as created
from that template.

## Open credentials and LLM gateway

A template can declare **credentials** or an **LLM gateway** as open fields, so whoever deploys it picks their own rather than being forced into one fixed credential or gateway.

### Open credentials

The template lists what it needs with a label, a credential type (environment variables, file, SSH key, or container registry), the keys or file variable it requires, and whether each is mandatory. In the deploy form, you see one picker per need showing only your saved credentials that match. They are added to any credentials the template fixes.

- **Environment variable needs** list the key names they accept (for example, `LLM_API_KEY` or `ANTHROPIC_API_KEY`). The picker shows only environment credentials that contain at least one of those keys.
- **File needs** specify the environment variable name (for example, `KUBECONFIG`). The picker shows only file credentials with that same variable name.
- **SSH key needs** accept any SSH credential.
- **Registry needs** accept any registry credential.

Required needs must be filled before the agent can be created. If a required need is missing, the form shows "Choose the credentials marked as required" and highlights the empty picker.

### Open LLM gateway

When a template has an open LLM gateway, the deploy form shows a dropdown of the admin-saved endpoints. Pick one and AgentHive copies its base URL and model list to the agent. For opencode agents, the gateway is also set as the default model. For an opencode template, the only saved endpoint is preselected. Attach a credential with the key for the gateway you choose.

If no saved endpoints are available, the form notes that an admin can add one in Settings.

## Save an agent as a template

Choose **Save as template…** in the **New instance** or **Edit agent** footer,
or in an agent's row actions. Enter a name and optional description, then
choose personal or shared access. Shared templates are available to all
users. The agent name, passwords, and hostnames are not saved; a saved config
is not kept in a shared template.

When saving an existing agent, AgentHive builds the template from its stored
setup. When saving from **New instance**, it uses the current form. You can
choose to open the template's **Parameters** step after saving.

From **Edit agent**, the template is built from the agent as it's stored, not
from changes you haven't saved yet. Settings left at their defaults, such as
the toolbox image and disk sizes, aren't pinned: agents created later get the
defaults current at that time.

**Network presets are saved.** When the fleet's agent egress is set to
**Restricted** ([network presets](../admin/network.md#agent-egress-presets)), the
presets chosen for the agent are stored in the template. Agents created from
the template start with those presets. If a saved preset no longer exists when
the template is used, the create fails with "unknown egress preset" — edit the
template to remove the missing preset, or use **Customise…** to fix the
settings before creating. When egress is **Open**, presets are not applied, so
the saved values have no effect.

When the egress proxy is available, templates also save whether the proxy is
enabled and the names in **Skip the proxy for**. The fleet mode takes
precedence over the template's proxy choice when an agent is created. Child
agents created by an agent that uses the proxy use it too.

## Create or edit a template

Choose **New template**, or **Edit** beside one of your templates. The editor uses the same steps as **New instance**. Enter a template name in the dialog header, then choose the agent type, mode, and settings to save. Add an optional description to help people recognize the template in the list.

The **Access** setting controls whether the template is personal or shared with every user. Only admins can change this setting. Shared templates can use only shared credentials and shared repositories, and cannot use a saved config. Hostnames use the defaults configured by AgentHive.

When the fleet's agent egress is **Restricted**, the preset picker in the
**Network** step saves the chosen presets with the template. When the egress
proxy is available, this step also saves the proxy choice and skipped names;
the fleet mode takes precedence when an agent is created. See [Network
presets](#save-an-agent-as-a-template) above for how they work.

## Set open fields

The **Parameters** step lets you choose which fields can vary: **Task instructions**, **Repositories**, **Tags**, **Credentials**, and **LLM gateway**. The first three can each be **Fixed**, **Open, optional**, or **Open, required**. An optional field falls back to the value saved in the template when no value is supplied.

![Parameters step of the Developer template: open repositories and tags, and the first credential need](../images/templates-parameters-editor.png)

For open repositories, choose **One of these repositories** to limit the choices to the listed SSH URLs, optionally with a fixed branch, or **Any SSH URL**. The SSH credential remains the one attached in the **Credentials** step.

### Credential needs

Under **Credentials**, add up to ten credential needs. Each need has:

- **Need ID**: a short identifier used in the deploy form
- **Label**: what the deployer sees (for example, "Model API key")
- **Credential type**: environment variables, file, SSH key, or container registry
- **Key names** (environment type): comma-separated list of accepted variable names
- **File environment variable** (file type): the variable name the file credential must use
- **Help text**: optional guidance shown to the deployer
- **Required**: whether the need must be filled to create the agent

### Open LLM gateway

Check **Let deployers choose an LLM gateway** to make the gateway an open field. The selected saved endpoint supplies its base URL and models to the agent.

Everything else stays fixed in the template: agent type, mode, capabilities, skills, the credentials attached in the **Credentials** step, images, storage, and other settings. Review the setup and choose **Save template**. If AgentHive rejects a reference or setting, the dialog stays open and displays the error so you can correct it.

## Agents created from a template

An agent created from a template shows "from template *name*" below its name in the agent list and on its agent page. The template reference is recorded at creation and is not affected by later template edits.

When the fleet's agent egress is **Restricted**, the agent inherits the presets saved in the template. See [Network presets](#save-an-agent-as-a-template) for how presets in templates work.

![Agent row showing "from template go-fixer" beneath the agent name](../images/templates-agent-row.png)
