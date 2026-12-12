# Templates

Templates save an agent setup so you can reuse its agent type, mode, repositories, capabilities, skills, credentials, and other create settings. A template stores references to saved credentials; it never stores their values. Agents created from a template keep their own settings if the template changes later.

## Browse templates

Open **Templates** in the sidebar to see templates you own and templates shared with you. Admins also see other users' templates and can filter the list by owner. Search by name or description, or filter by access and agent type.

![Templates page showing a personal template (go-fixer) and a shared template (image-builder), with the Used by column listing an orchestrator](../images/templates-page.png)

The list shows the agent type and mode, which fields are open, and whether each template is personal or shared. The **Used by** column lists the orchestrators allowed to create agents from the template (see [AgentHive access](capabilities/agenthive-access.md)). A template they use can't be deleted until it's removed from their list.

You can edit your own templates. Shared templates are read-only for regular users; use **Duplicate** to make a personal copy. Duplicating a template that refers to a credential or repository unavailable to you can fail, with a message explaining which reference cannot be copied. Admins can edit shared templates and share or stop sharing templates they manage.

Deleting a template does not affect agents already created from it.

## Create an agent from a template

On the Templates page, choose **Use**, or choose **New instance** and switch
from **Blank** to **From template**. Pick a template from **Mine** or
**Shared by admins**; search narrows the list by name, description, agent type,
or mode. Shared templates that need a setting you cannot use stay visible with
the reason, and **Create** is disabled until an admin changes the setting or
you choose **Customise…**.

![From template picker showing Mine and Shared by admins groups](../images/templates-picker.png)

Enter an agent name and fill in the template's open fields. These can be task
instructions, one of the listed repositories (or an SSH URL, if allowed), and
tags. The fixed part of the setup is shown below the fields. **Change
template** returns to the picker. AgentHive checks the name and supplied
values before creating the agent, so errors leave the dialog open.

![Fill form for a template with open repository and tags fields, showing the fixed settings below](../images/templates-fill-form.png)

Choose **Customise…** to copy the template into the normal **Blank** form and
change any setting. The new agent is independent and is not marked as created
from that template.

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

## Create or edit a template

Choose **New template**, or **Edit** beside one of your templates. The editor uses the same steps as **New instance**. Enter a template name in the dialog header, then choose the agent type, mode, and settings to save. Add an optional description to help people recognize the template in the list.

The **Access** setting controls whether the template is personal or shared with every user. Only admins can change this setting. Shared templates can use only shared credentials and shared repositories, and cannot use a saved config. Hostnames use the defaults configured by AgentHive.

## Set open fields

The **Parameters** step lets you choose which of three fields can vary: **Task instructions**, **Repositories**, and **Tags**. Each can be **Fixed**, **Open, optional**, or **Open, required**. An optional field falls back to the value saved in the template when no value is supplied.

![Template editor on the Parameters step showing mode toggles for Task instructions, Repositories, and Tags](../images/templates-parameters-editor.png)

For open repositories, choose **One of these repositories** to limit the choices to the listed SSH URLs, optionally with a fixed branch, or **Any SSH URL**. The SSH credential remains the one attached in the **Credentials** step.

The agent type, mode, capabilities, skills, credentials, images, storage, and other settings remain fixed in the template. Review the setup and choose **Save template**. If AgentHive rejects a reference or setting, the dialog stays open and displays the error so you can correct it.

## Agents created from a template

An agent created from a template shows "from template *name*" below its name in the agent list and on its agent page. The template reference is recorded at creation and is not affected by later template edits.

![Agent row showing "from template go-fixer" beneath the agent name](../images/templates-agent-row.png)
