# Terminal, browser, shell and logs

This guide covers the interactive surfaces on an instance. The REST API
reference has the full [route behavior and response details](../index.md).

## Before you connect

Use the instance **ID** from your own create response or the instance list.
The examples below use `https://agenthive.example.test` and synthetic IDs;
replace them with your AgentHive URL and ID. In `auth.mode: local` or
`auth.mode: proxy`, the caller must be signed in and own the instance, or be
an admin. API key calls need a **full-scope** key: these sensitive routes are
not available to read-only keys. With `auth.mode: none`, omit the bearer
header. See [base URL and authentication](conventions.md#base-url-and-authentication).

## Uploading files in TTY and Bash

In a persistent instance's **TTY** or **Bash** tab, drop files onto the
terminal or paste an image from the clipboard. AgentHive uploads each file into
`$AGENTHIVE_UPLOADS_DIR` on the instance's persistent Data volume, then inserts
its path at the terminal prompt. Batches are limited to 10 files, 50 MiB per
file. Clear uploads you no longer need with
`rm -rf "$AGENTHIVE_UPLOADS_DIR"/*`.

The **Files** tab also uploads to the uploads folder, `/workspace`, the
agent's config home, or `/tmp`. You can choose a subfolder except under
Uploads. Files in Config are included in saved configs; files larger than
5 MiB require confirmation in the UI. Temp files are cleared when the agent
restarts. The Files tab uses the same per-file upload limit as terminal drops.

The upload API accepts one raw request per file. `dest` selects `uploads`
(the default), `workspace`, `config`, or `tmp`. `subpath` selects a relative
subfolder and is optional; it is not allowed for `uploads`. Path escapes and
`.git` paths are rejected. Set `overwrite=true` to replace an existing file;
otherwise an existing target returns `409` with `exists` and `path` fields.
Invalid destinations or paths, an invalid `overwrite` value, and read-only
locations return `400`. A file over the configured upload limit returns
`413`.

```sh
curl -H 'Content-Type: application/octet-stream' --data-binary @file.png \
  "$AH/api/instances/$INSTANCE_ID/files?name=file.png&dest=workspace&subpath=my-repo%2Ftestdata"
```

The server treats `name` as a file name, not a path. For the Uploads
destination, it adds a unique prefix to the sanitized name. The **Files** tab
shows the resulting path after upload and offers **Copy path** and **Insert
into terminal**.

`GET /api/version` reports the active limit in the `maxUploadBytes` field.

The request must include `Content-Length`; `curl --data-binary @file` sends
it automatically. Chunked requests without a length receive 411.

This requires owner access and a full-scope API key. Older agents need an
update and restart before the configured uploads directory is available; until then the API returns
409.

Set `AH_TOKEN` from a secret manager or a secure local input method. Do not
put a real key in a command, URL, script, shell history, terminal recording,
or shared log; do not enable shell tracing. The examples never print the key.
Avoid passing a real key in command-line arguments to WebSocket clients, since
some systems expose process arguments to other users.

```sh
AH_URL='https://agenthive.example.test'
INSTANCE_ID='bcdfghjklmnp'
# Set AH_TOKEN securely when auth.mode is local, OIDC or proxy.
```

## Terminal and browser

These are browser surfaces, not JSON APIs. Open the instance page in the
AgentHive UI and select **Terminal** or **Browser**. The terminal route
proxies ttyd; the browser route proxies the Chromium noVNC UI. They require a
running persistent instance with the matching terminal or browser capability
enabled. The browser route also requires the browser sidecar to be ready.
Task-mode logs are described below; tasks do not expose these persistent
instance surfaces.

The authenticated bare route redirects to a short-lived, instance-bound
token path so the sandboxed iframe can load its assets and WebSocket without
session cookies. Treat that tokenized URL as a bearer link: do not copy it to
chat, tickets, shell commands, or logs. Reload the UI if it expires. The
upstream terminal/browser password is injected by AgentHive and is not
returned to the client. A missing capability returns `400`, a missing
instance `404`, and an upstream that is not ready can return `502`.

The proxy strips upstream `X-Frame-Options`, `Access-Control-Allow-Origin`,
`Access-Control-Allow-Headers`, and `Cross-Origin-Resource-Policy` headers so
the iframe can render. It then sets `Access-Control-Allow-Origin: *` and
`Referrer-Policy: no-referrer`.

For direct browser access, use the signed-in AgentHive UI so the initial
request can authenticate and mint the iframe token. Do not paste a raw
tokenized URL into a shared browser or use `curl -v` on it.

### Extension surface proxy {#extension-surface-proxy}

AgentHive can proxy extension surfaces (web share, code-server, and any
capability with `proxy: true` on its surface definition) through its own URL
at `GET /api/instances/{id}/surfaces/{capability}/{key}/`. The bare path
redirects to a short-lived tokenized form, the same way the terminal and
browser routes work. The tokenized URL is bound to the instance and the
specific surface (its part is `surfaces:<capability>:<key>`), so a token for
the terminal or browser won't open an extension surface.

The response includes `Content-Security-Policy: sandbox allow-scripts
allow-downloads; frame-ancestors 'self'`, giving the iframe an opaque origin
that can't access the AgentHive session. The proxy strips the caller's
credential headers and injects the surface's HTTP Basic auth server-side.
Upstream `WWW-Authenticate` headers are removed so the surface's login
prompt doesn't reach the user.

A surface without `proxy: true`, a disabled capability, a task agent, or an
unknown key all return `404`. A stopped agent or a Service that doesn't
exist yet returns `502`. The proxy re-checks access on WebSocket connections
every minute and closes the connection if access is revoked.

### Terminal tabs

Agents with a terminal (persistent Claude Code, Codex and pi, and opencode
with the Terminal capability) can have up to four terminal sessions, the
UI's tabs, including the default `agent` session:

- `GET /api/instances/{id}/sessions` lists the running sessions and returns
  `maxSessions`.
- `POST /api/instances/{id}/sessions` starts a detached session and returns
  `201` with its `name`. The body `{"name": "<name>"}` is optional; without
  it AgentHive picks the lowest free `tab-N`, starting at `tab-2`. A name
  must match `^[a-z0-9][a-z0-9-]{0,31}$` and can't be `agent` (`400`). An
  existing name, or a fifth session, returns `409`.
- `DELETE /api/instances/{id}/sessions/{name}` ends a session and returns
  `204`. `agent` can't be ended (`409`; it's re-created on the next
  connection), an unknown name returns `404`, an invalid one `400`.

To open a session in the terminal, add `?arg=<name>` to the terminal path;
an invalid name returns `400`. The routes need the same access as the
terminal: the agent's owner or an admin. Sessions share the agent's
workspace and memory, so an out-of-memory kill of the container ends all of
them. See [Work with an agent](../../use/agent-page.md#terminal-tabs) for
the UI.

## Copy terminal history

`GET /api/instances/{id}/terminal-history` returns the running agent's tmux
pane history as `text/plain`. It requires owner access and is audited as a
sensitive read; read-only API keys cannot call it. The response is capped at
8 MiB. When older output is omitted, the response includes
`X-AgentHive-Truncated: true`. A missing tmux session returns `409`.

The TTY tab's **Copy pane history** action uses this route. If browser clipboard
access is denied after the request, the UI downloads the captured text instead.

## Shell over WebSocket

`GET /api/instances/{id}/shell` opens an interactive shell in the running
instance's main container through Kubernetes `pods/exec`. This endpoint is a
WebSocket, not a JSON response. It checks the caller and instance ownership
before upgrade, and rejects cross-origin WebSocket requests. Pre-upgrade
errors include `400` for an invalid `as` value or a pod that is not running,
and `404` for a missing instance. A read-only key cannot open it.

The optional `as` query parameter accepts `root` or `agent` (default
`root`). Both values currently connect as the agent container user; the
parameter is retained for compatibility. The shell chooses `bash` when
available, otherwise `sh`. The WebSocket exchanges JSON messages:

```json
{"type":"stdin","data":"pwd\r"}
{"type":"resize","cols":120,"rows":40}
```

The server sends `{"type":"stdout","data":"…"}` messages. The following
bounded Python client sends a harmless `printf` and exits the shell. It reads
at most 32 frames / 64 KiB of output, with a 10-second connection and
per-read timeout (at most 320 seconds total). It requires Python 3 and the
third-party `websocket-client` package:

```sh
python3 -m pip install websocket-client
export AH_URL='https://agenthive.example.test'
export INSTANCE_ID='bcdfghjklmnp'
# Set AUTH_MODE=none when auth.mode is none; otherwise enter a full-scope key.
if [ "${AUTH_MODE:-local}" != none ]; then
  AH_TOKEN="$(python3 -c 'import getpass; print(getpass.getpass("Full-scope AgentHive API key: "))')"
  export AH_TOKEN
fi

python3 - <<'PY'
import json
import os
import re
import sys
from urllib.parse import quote

import websocket

base = os.environ["AH_URL"].rstrip("/")
instance_id = os.environ["INSTANCE_ID"]
if not re.fullmatch(r"[A-Za-z0-9_-]+", instance_id):
    sys.exit("INSTANCE_ID must contain only letters, digits, _ or -")
if not base.startswith(("https://", "http://")):
    sys.exit("AH_URL must start with https:// or http://")

url = base.replace("https://", "wss://", 1).replace("http://", "ws://", 1)
url += "/api/instances/" + quote(instance_id, safe="") + "/shell?as=agent"
token = os.environ.get("AH_TOKEN")
headers = ["Authorization: Bearer " + token] if token else []

try:
    # The endpoint accepts a missing Origin header from non-browser clients.
    # The token is sent only in the HTTP header.
    ws = websocket.create_connection(
        url, timeout=10, header=headers, suppress_origin=True
    )
    try:
        ws.send(json.dumps({"type": "stdin", "data": "printf 'AgentHive shell example'; exit\r"}))
        output_bytes = 0
        for _ in range(32):
            try:
                frame = ws.recv()
            except websocket.WebSocketConnectionClosedException:
                break
            if not frame:
                break
            if isinstance(frame, bytes):
                frame = frame.decode("utf-8", errors="replace")
            message = json.loads(frame)
            if message.get("type") != "stdout":
                continue
            data = message.get("data", "")
            remaining = 65536 - output_bytes
            if remaining <= 0:
                break
            chunk = data.encode("utf-8")[:remaining]
            sys.stdout.write(chunk.decode("utf-8", errors="replace"))
            output_bytes += len(chunk)
            if "[session ended:" in data or output_bytes >= 65536:
                break
    finally:
        ws.close()
except websocket.WebSocketTimeoutException:
    sys.exit("WebSocket timed out after 10 seconds")
except websocket.WebSocketException as exc:
    # Do not print request headers or the configured token.
    sys.exit("WebSocket failed: " + type(exc).__name__)
PY
unset AH_TOKEN
```

The token is read without echo by Python's `getpass` in the POSIX `sh`
setup (or supplied through the environment) and sent in an Authorization
header; it is never placed in the URL, passed as a process argument, or
printed by the client. `unset` clears the shell variable after the example.
With `auth.mode: none`, set `AUTH_MODE=none` and leave `AH_TOKEN` unset; the
request then has no Authorization header.
If the socket closes or the example times out, check that the instance is
still running before reconnecting.

## Task logs

`GET /api/instances/{id}/logs` is available only for task-mode instances.
It returns a plain-text snapshot by default; `follow=true` opens a
Server-Sent Events (SSE) stream while the task is running. Both responses may
contain prompts, source code, or tool output, so store or display them only
where that data is permitted.

Fetch a bounded tail without printing the API key. This example writes the
response to a local file; choose a protected path and remove it when no
longer needed.

```sh
umask 077
curl --fail --silent --show-error \
  -H "Authorization: Bearer ${AH_TOKEN}" \
  "${AH_URL}/api/instances/${INSTANCE_ID}/logs?tailLines=100" \
  -o task.log
```

For live output, curl can consume the SSE stream. Use `--no-buffer` so events
appear as they arrive, and avoid `-v` or shell tracing when credentials are
present.

```sh
curl --fail --silent --show-error --no-buffer \
  -H "Authorization: Bearer ${AH_TOKEN}" \
  -H 'Accept: text/event-stream' \
  "${AH_URL}/api/instances/${INSTANCE_ID}/logs?follow=true&tailLines=100"
```

The stream response uses `Content-Type: text/event-stream` and
`X-Accel-Buffering: no`. `SinceTime` is used to resume Kubernetes log reads
from the event timestamp supplied by `Last-Event-ID` (or `lastEventId`).
Frames are `event: chunk` for output, `event: done` at exit, and `: keepalive`
comments during quiet periods.

SSE `chunk` events carry log lines, `done` means the container exited, and
keepalive comments are sent during quiet periods. `tailLines` defaults to
1000 and is capped at 10000. Reconnecting clients can send `Last-Event-ID`
with an event timestamp; it resumes after that timestamp. The `lastEventId`
query parameter is a fallback when setting the header is not possible.

The snapshot returns `400` for a persistent instance and `404` for a missing
instance. A stream can return `409` while the task pod/container is not ready,
or `410` after its pod is gone and the task is finished; use the instance's
`taskOutput` in that case. A stream is tied to the HTTP connection and ends
when the client disconnects or the container exits. Task output and logs have
their own retention behavior; see [task lifecycle](tasks.md#task-mode-instances).

## Lifecycle and access

Stopping or deleting an instance makes its interactive surfaces unavailable.
Terminal and browser iframe tokens expire (12 hours, or 1 hour in proxy auth
mode), are bound to one instance and caller, and stop authorizing when the
instance is transferred or deleted. Reload the instance page to mint a new
token. Logs are task-only; once a task pod has been removed, the logs route
returns `410` and the instance record's captured `taskOutput` is the available
summary. Delete task instances using the normal instance lifecycle documented
in [Working with agents](working-with-agents.md#deletion-protection-and-deletion).
