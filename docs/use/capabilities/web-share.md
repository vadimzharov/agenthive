# Web share

The Web share capability adds a small read-only web server next to the
agent. Whatever the agent writes to `/workspace/public` is served over
HTTP: HTML pages render in the browser, and other files can be downloaded
from a directory listing.

The server uses rclone's `serve http` command. It mounts the workspace
read-only, runs as UID 1000 with a read-only root filesystem and all
capabilities dropped. It serves only files — it doesn't run scripts or
applications.

## How to enable and configure

Add **Web share** on the **Capabilities** step. Open **Configure** to set
its external URL:

- Tick **Share web server** and either type a hostname or tick **Generate
  default hostname** for `hive-<id>-share.<domain>`.
- Leave it empty for no external URL. The agent can still write files to
  `/workspace/public` and tell you the path.

## How to access it

- **From an external URL**: use the hostname you configured. The address
  uses the protection selected in **Protected by**: Password asks for the
  username (`share`) and password, while AgentHive sign-in asks you to sign
  in and checks your access to the agent. In Password mode, copy the
  password from the Agents table's **Copy Web share password** button.
- **Folder listings**: a folder URL always shows a directory listing, even
  when the folder has an `index.html`. Link to a site's page directly
  (e.g., `…/site/index.html`), not the folder URL, to render it.
- **From the agent**: the agent uses the `$AGENTHIVE_SHARE_URL` environment
  variable to construct links. If the URL is empty, the external URL
  hasn't been enabled yet.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent only
- **Toolbox**: no

## Security

- Only `/workspace/public` is served. The rest of the workspace, config,
  and credentials are not reachable.
- Anyone with the URL and password can read the entire shared folder.
  Don't let the agent put secrets, credentials, or private keys there.
- The server only hands out static files. Build output (HTML, CSS, JS,
  images, archives) and copy it into the shared folder.
- Content is served from the share's own host, never from AgentHive's
  origin, so a shared page can't call the AgentHive API with the viewer's
  session.

## Fleet settings

Admins can configure the web share image (defaults to `rclone/rclone`)
and resource limits on the Harness page under
**Capabilities → Web share → Fleet settings**.

## See also

- [External URLs](../external-urls.md#share-pages-and-files): the web
  share's external URL details
- [The security model](../../concepts/security-model.md): web share security
