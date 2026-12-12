# Templates

Templates save an agent setup so you can reuse its agent type, mode, repositories, capabilities, skills, credentials, and other create settings. A template stores references to saved credentials; it never stores their values. Agents created from a template keep their own settings if the template changes later.

## Browse templates

Open **Templates** in the sidebar to see templates you own and templates shared with you. Admins also see other users' templates and can filter the list by owner. Search by name or description, or filter by access and agent type.

The list shows the agent type and mode, which fields are open, and whether each template is personal or shared. The **Used by** column is reserved for orchestrators and currently shows a dash.

You can edit your own templates. Shared templates are read-only for regular users; use **Duplicate** to make a personal copy. Duplicating a template that refers to a credential or repository unavailable to you can fail, with a message explaining which reference cannot be copied. Admins can edit shared templates and share or stop sharing templates they manage.

Deleting a template does not affect agents already created from it.

## Create or edit a template

Choose **New template**, or **Edit** beside one of your templates. The editor uses the same steps as **New instance**. Enter a template name in the dialog header, then choose the agent type, mode, and settings to save. Add an optional description to help people recognize the template in the list.

The **Access** setting controls whether the template is personal or shared with every user. Only admins can change this setting. Shared templates can use only shared credentials and shared repositories, and cannot use a saved config. Hostnames use the defaults configured by AgentHive.

## Set open fields

The **Parameters** step lets you choose which of three fields can vary: **Task instructions**, **Repositories**, and **Tags**. Each can be **Fixed**, **Open, optional**, or **Open, required**. An optional field falls back to the value saved in the template when no value is supplied.

For open repositories, choose **One of these repositories** to limit the choices to the listed SSH URLs, optionally with a fixed branch, or **Any SSH URL**. The SSH credential remains the one attached in the **Credentials** step.

The agent type, mode, capabilities, skills, credentials, images, storage, and other settings remain fixed in the template. Review the setup and choose **Save template**. If AgentHive rejects a reference or setting, the dialog stays open and displays the error so you can correct it.
