# Browser

The Browser capability adds a full Chromium browser as a sidecar container
in the agent's pod. The agent controls it from code through the Chrome
DevTools Protocol (CDP). A human can watch and drive the browser through
the noVNC web UI on the agent's **Browser** tab, or from an external URL.

Chromium's own sandbox is disabled (`--no-sandbox`) because the restricted
Pod Security Standard doesn't allow the user namespaces it needs. The
browser runs as UID 1000 with a read-only root filesystem and all
capabilities dropped. See [the security model](../../concepts/security-model.md)
for the trade-offs.

## How to enable and configure

Add **Browser** on the **Capabilities** step. Open **Configure** to set
its external URL:

- Tick **Web UI** and either type a **Host** or leave **Host** empty for
  the default `hive-<id>-browser.<domain>`. The default needs a domain in
  **Settings → Domain**; without one, type a host.
- Leave **Web UI** unticked for no external URL. The agent's **Browser** tab
  still works.

The Browser and Browser (headless) capabilities are mutually exclusive:
adding one removes the other. In task mode, both are for the agent only: there's
no desktop to watch.

![Capabilities step with the Browser added; Browser (headless) is in the picker](../../images/create-browser-choice.png)

## How to use it

- **From the dashboard**: open the agent's **Browser** tab to see the
  browser desktop.
- **From an external URL**: use the hostname you configured. Choose
  **Password** or **AgentHive sign-in** in Configure. In Password mode, copy
  the credential from the Agents table's **Copy Browser password** button.
- **From the agent**: the agent drives the browser through CDP on
  `localhost:9222`, using the browser skill's helper scripts.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: yes (the CDP helper runs on the toolbox's `node`)

## Fleet settings

Admins can configure the browser image (repository and tag) and resource
requests/limits on the Harness page under **Capabilities → Browser →
Fleet settings**.

## See also

- [Browser (headless)](browser-headless.md): the agent-only variant
- [External URLs](../external-urls.md): setting up the browser's hostname
- [The security model](../../concepts/security-model.md): browser sandbox
  trade-offs
