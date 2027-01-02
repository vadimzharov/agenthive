# Security model

A coding agent runs whatever code it decides to run, and can be tricked
into running code it shouldn't, by a malicious web page, a poisoned
dependency or a prompt hidden in a file. AgentHive assumes that can happen.
Instead of trusting the agent, it limits what the agent can get to: each
agent gets only what you give it, inside a sandbox built from standard
Kubernetes controls.

This page explains that model and its limits. The
[security reference](../reference/security.md) has the details for admins
and auditors.

## What keeps an agent contained

**Its own namespace.** Every agent runs in its own Kubernetes namespace,
`hive-<id>`, with a random ID. Agents don't share files, volumes or
secrets.

**No special privileges.** The agent runs as an ordinary user (UID 1000),
not root, with every Linux capability removed. Its namespace enforces the
`restricted` Pod Security level, the strictest Kubernetes has, so nothing
in it can run privileged or reach into the node.

An agent's owner can also turn on a read-only root filesystem for that agent. Writes then
need to go to mounted storage such as the workspace or home directory; tools
that install files elsewhere may fail. See [All agent options](../reference/agent-options.md#read-only-root-filesystem).

**No access to Kubernetes.** The agent gets no Kubernetes credentials. The
one exception is the Kubernetes sandbox capability, which gives it admin
access to one extra namespace of its own, `hive-<id>-sandbox`, and nothing
else.

**Only the tools you give it.** The agent starts from a minimal image. The
toolbox, which is on by default, adds git, compilers, kubectl and the rest;
capabilities such as a browser, a BuildKit daemon or a container registry
are added one by one, and services like BuildKit and the registry run in
separate namespaces. See [The harness](harness.md).

**Only the credentials you attach.** An agent sees an SSH key or an API
token only if you attached it. Credential values are write-only in
AgentHive: nobody can read one back through the UI or the API.

**Nothing connects in unless allowed.** Each agent namespace denies
incoming connections except to the agent's own UI ports, and with
`networkPolicy.exposedPorts: restricted` other users' agents can't reach
those either. See [Network isolation](../admin/network.md).

**A stronger wall, if you want one.** With gVisor or Kata Containers
installed on your cluster, an agent can run on a sandboxed kernel or in a
lightweight VM instead of sharing the node's kernel. See
[Runtime class](../reference/agent-options.md#runtime-class).

**Per-user access.** In `local`, `oidc` and `proxy` auth modes, users see
and use only their own agents and credentials, and every change is written
to an audit log. OIDC sign-in uses PKCE, signed state and nonce, a signed
session cookie, and optional group or verified-email-domain allow-lists.
See [Sign-in setup](../admin/sign-in.md#oidc-mode) and
[Users and access](../admin/users-and-access.md).

## What an agent can still do

These are deliberate trade-offs, or limits you should plan for:

- **It can use every credential you attach.** Attached secrets are
  environment variables in the agent's container, so the agent, and any
  command it runs, can read them. Attach only what the job needs, and
  prefer narrow, short-lived tokens.
- **It can connect out to anywhere by default.** AgentHive limits incoming
  connections, not outgoing ones: agents need git, package registries and
  LLM APIs. The **Agent egress** switch on the **Network** page can
  restrict outbound traffic with egress presets. See
  [Agent egress presets](../admin/network.md#agent-egress-presets). With the
  optional [egress proxy](../admin/network.md#egress-proxy), agents reach the
  internet only through AgentHive's proxy, which refuses private addresses
  and logs every connection. It still allows any public host.
- **Network rules depend on your cluster.** NetworkPolicies only work if
  your cluster's network plugin enforces them. Plain flannel doesn't.
- **The browser runs without Chromium's own sandbox.** That sandbox needs
  privileges the `restricted` level doesn't allow, so a malicious web page
  that breaks out of the browser lands in the browser's container, inside
  the agent's pod. Point the browser at sites you'd let the agent visit
  anyway.
- **The Docker build capability is the most privileged part.** BuildKit
  needs a namespace with the `privileged` Pod Security level. In its
  default rootless mode it still runs as a normal user, and with Kubernetes
  user namespaces its root isn't root on the node. Admins choose the mode;
  see [Docker build isolation](../admin/harness-page.md#buildkit-isolation).
- **External agent URLs use Password or AgentHive sign-in.** The terminal,
  browser, opencode web UI, code-server IDE, web share and supported
  capability pages can use either mode. Password is a convenience, not real
  protection: if a URL in Password mode is reachable from the internet, put
  an authenticating proxy in front or switch it to AgentHive sign-in.

### Agents that create agents

The optional **AgentHive access** capability gives an agent a key that can
act only for its owner and only on its own children. It can create task or
persistent children, follow their work, read their output, and delete them.
Children belong to the same owner and cannot create children of their own. The capability is unavailable when AgentHive authentication is
off. An owner can see the key's issue and last-use times and rotate it from
the parent agent page; the key value is never displayed there.

This capability grants meaningful reach through the parent. A child can use
any credential, repository, skill or saved configuration available to the
owner that the orchestrator chooses to attach. Saved configurations can
contain CLI logins. A child also uses compute. Treat a parent with this capability as
trusted to pass those resources to its children. Keep the orchestrator's
own credentials and permissions limited, and configure a modest child limit.
Deleting a parent deletes its children; a protected child prevents the
cascade until protection is removed. Finished task children are cleaned up
after the fleet's configured retention period, 24 hours by default.

## What you're trusting

AgentHive itself needs broad permissions to create namespaces and
workloads for agents: whoever controls AgentHive effectively controls the
cluster. Use `auth.mode` `local`, `oidc` or `proxy` on any cluster other
people can reach, protect admin accounts and API keys like cluster-admin credentials,
and limit who can change things in AgentHive's own namespace. See
[AgentHive's permissions](../reference/security.md#agenthive-rbac-and-compromise-impact).
