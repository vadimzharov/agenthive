# Troubleshooting

Use this page when an agent does not start or another part of AgentHive is not
working as expected. The agent's **Status** tab shows the current phase, the
reason, recent events and, when available, container logs. A pod is the
Kubernetes unit that runs an agent or one of its supporting services.

When an agent fails to start, use **Ask helper** on its **Status** tab to ask
about the failure. Recent log lines are optional and may contain secrets.

## An agent stays in Provisioning or becomes Degraded

**What you see:** The phase badge stays **Provisioning** or changes to
**Degraded**. The line under it may say `ImagePullBackOff`, `CrashLoopBackOff`,
`Unschedulable`, or that a volume is waiting to bind.

**Why:** Kubernetes has not been able to start the agent or a supporting
service. Common causes are an unavailable image, an image volume the API
server or node runtime cannot use, a container that keeps exiting, no node
with enough resources, or storage that the cluster cannot provide.
Provisioning changes to Degraded after the startup wait expires.

**What to do:** Open the agent's **Status** tab. Check the reason, pod events
and previous container logs. Correct the image or its registry access, adjust
resources or storage, or ask the cluster administrator to resolve scheduling
or storage capacity. The **Status** tab can show a stalled phase and pod events
before any container starts. See [Agents and the Hive view](../use/agents.md#phase-badge)
and [Work with an agent](../use/agent-page.md#status).

For an agent using **Image volume** delivery, also see
[An agent does not start with Image volume delivery](#an-agent-does-not-start-with-image-volume-delivery).

## An agent does not start with Image volume delivery

**What you see:** The agent stays in **Provisioning** or becomes **Degraded**.
Its **Status** tab shows `StartError`, and an entry under **Recent events**
contains `tini: no such file or directory`. The container logs are empty,
because the container never starts.

**Why:** The Kubernetes API server accepted an image volume but did not keep it
in the pod, or the container runtime on the selected node cannot use image
volumes. AgentHive cannot detect this for every node before an agent starts.

**What to do:** Edit the agent and choose **Copy** for Toolbox delivery. An
administrator can set `instanceDefaults.toolsDeliveryMode` to `copy` in the
AgentHive Helm values and upgrade AgentHive to make that the default for new
agents. Existing agents keep their saved mode until edited.

## A Claude Code or Codex agent is stuck in Init:Error

**What you see:** The agent or task does not start, and its status shows
`Init:Error` for `agent-cli-install`. The init container cannot download the
CLI package from the npm registry. Task agents download the package on every
run; persistent agents reuse the installed package until its pinned version
changes.

**What to do:** Allow egress to the npm registry, configure a fleet-wide npm
registry mirror with `PUT /api/settings/npm-registry`, or change the agent
definition to use an image that already contains the CLI. Check the cluster's
network restrictions, including its egress NetworkPolicy and restricted
network mode. An air-gapped cluster needs a reachable mirror or an image with
the CLI. See [Network isolation](../admin/network.md).

## An agent definition is invalid

**What you see:** The Harness **Agents** tab shows a validation reason for a
built-in definition, or an invalid custom definition is missing from the
Create dialog.

**Why:** A definition was edited into an invalid state. Agents using an
invalid built-in definition render from the shipped built-in version. Agents
using an invalid custom definition cannot render until the definition is
valid again.

**What to do:** Open the definition from the Harness **Agents** tab, review
the validation reason, and correct the YAML. For an edited built-in
definition, **Reset to built-in** restores the shipped version.

## An image-based agent says "command not found"

**What you see:** The agent cannot start its CLI or a command installed in its
image, and reports `command not found`.

**Why:** AgentHive sets the container's `PATH`; an image's own `ENV PATH` is
not retained. A CLI installed in a nonstandard directory may therefore be
missing from the executable search path.

**What to do:** Add the CLI's directory to `install.extraPath` in the agent
definition, such as `/opt/hermes/bin`, then update agents that show **Update
available**. See [Create your own agent](../admin/create-your-own-agent.md#start-from-a-built-in-definition).

## A repository clone fails

**What you see:** The phase is **Failed**, or the status line starts with
`clone` and shows a Git error such as `Permission denied (publickey)`,
`Host key verification failed`, `REMOTE HOST IDENTIFICATION HAS CHANGED`,
`Repository not found`, or `Remote branch … not found`. While AgentHive
retries a failed create, its last clone error and a hint remain in the banner.

**Why:** Git could not authenticate to the repository, trust its SSH host,
find the repository, or find the requested branch or tag.

**What to do:** In the **Status** tab, read the error for each repository.
Check the repository URL and branch or tag, then attach an SSH credential
that can read the repository and trusts its host. Choose **Edit & retry** to
correct the settings and try creation again. See
[Create an agent](../use/create-agent.md#step-2-repositories)
and [Credentials](../use/credentials.md).

If the error says the remote host identification has changed, compare the
server's current SSH host key with the credential's `known_hosts` entry. If
the server's key changed, update that entry. If the server key is expected,
check that the cluster nodes' DNS resolves the host to the intended server.

## Local sign-in fails over plain HTTP

**What you see:** You submit the local login form, but AgentHive does not keep
you signed in.

**Why:** Local sign-in uses a `Secure` session cookie. Browsers send that
cookie only over HTTPS, except for a local connection such as
`kubectl port-forward` to `localhost`.

**What to do:** Serve AgentHive over HTTPS, or access it through a local
port-forward. See [Sign-in setup](../admin/sign-in.md#local-accounts).

## The terminal says "Press ⏎ to Reconnect" behind a sign-in proxy

**What you see:** With `auth.mode=proxy`, the dashboard works, but the
**TTY**, **Bash** or **Browser** tab keeps showing "Press ⏎ to Reconnect".

**Why:** These tabs load in frames that prove access with a short-lived token
in the address instead of your login. The proxy asks those requests to log in
again, so the frame never connects.

**What to do:** Ask an administrator to let `GET` requests matching
`^/api/instances/[^/]+/(terminal|browser)/t/` through the proxy without a
login (for oauth2-proxy, `--skip-auth-route`). See
[Proxy settings AgentHive needs](../admin/sign-in.md#proxy-settings-agenthive-needs).

## "Failed to fetch" instead of Session expired behind a sign-in proxy

**What you see:** With `auth.mode=proxy`, after a while the UI shows
"Failed to fetch" errors instead of a **Session expired** message with a
**Reload** button.

**Why:** When your session at the proxy ends, the proxy redirects API calls
to its login page. The browser can't follow that redirect for a background
request, so the request fails. AgentHive can only offer **Reload** when the
proxy answers with `401`.

**What to do:** Reload the page to sign in again. Ask an administrator to
make the proxy answer API calls with `401` instead of a redirect (for
oauth2-proxy, `--api-route=^/api/`). See
[Proxy settings AgentHive needs](../admin/sign-in.md#proxy-settings-agenthive-needs).

## An agent's public hostname times out

**What you see:** The dashboard works, but an agent's public hostname does
not answer when `networkPolicy.exposedPorts` is `restricted`.

**Why:** Restricted access allows agent UI traffic only from configured
network peers. The ingress controller or Gateway that handles the hostname
may not be included; Cilium's Gateway needs its own allow rule.

**What to do:** Ask an administrator to add the ingress controller's
namespace to `networkPolicy.ingressFrom`. For Cilium Gateway, keep
`ciliumGatewayIngress` set to `auto` and confirm the cluster's network plugin
supports the required policy. See [Network isolation](../admin/network.md#keep-users-agents-apart)
and [Cilium's Gateway API](../admin/network.md#ciliums-gateway-api).

## A file upload is rejected with HTTP 413

**What you see:** Uploading a file returns `413 Request Entity Too Large`.

**Why:** The upload exceeds the size limit configured on AgentHive or on the
ingress proxy in front of it.

**What to do:** Ask an administrator to check the ingress request-size limit
and AgentHive's `uploads.maxFileSize` setting. Increase the applicable limit
if the file should be accepted. See [Install AgentHive](../admin/install.md)
for chart configuration.

## An agent restarted unexpectedly

**What you see:** A persistent agent has restarted without an Update, Restart
or Stop action.

**Why:** AgentHive reports the last observed unplanned pod eviction or agent
container exit in `lastRestart` on the instance response. Its message can name
an `emptyDir` size limit or an out-of-memory kill. The timestamp is when the
pod or container ended.

**What to do:** Check the **Status** tab or the API response for `lastRestart`.
For a home folder limit, keep worktrees and large files in `/workspace`, or
raise **Home folder size** in Settings, then use **Update** and **Restart**.
If the field is absent, ask an administrator to inspect Kubernetes pod events
and logs; AgentHive may not have observed a reportable event.

## An agent shows Restart pending

**What you see:** The agent list shows **Restart pending** after you save a
change.

**Why:** Some changes are saved immediately but take effect only after the
agent restarts. The running agent continues with its current configuration
until then.

**What to do:** When it is safe to interrupt the agent, use **Restart pending**
to restart it. See [Agents and the Hive view](../use/agents.md#stopping-and-starting-agents)
and [Agent lifecycle](../concepts/agent-lifecycle.md).

## An agent shows Update available

**What you see:** The agent list shows **Update available**.

**Why:** AgentHive has a newer instance chart or a changed fleet default or
capability definition that can be applied to this agent.

**What to do:** Review the update details, then use **Update available** to
apply them. Restart the agent if the UI shows **Restart pending** afterward.
See [Agents and the Hive view](../use/agents.md#staying-up-to-date)
and [Upgrade AgentHive](../admin/upgrade.md).

## A tool reports "Read-only file system"

**What you see:** A command fails with `Read-only file system`, often while
installing a tool or writing a file outside the workspace.

**Why:** **Read-only root filesystem** is enabled for this agent, and the
command is trying to write somewhere that is not mounted writable storage.

**What to do:** Install tools in the workspace or home directory when
possible. If the tool must write elsewhere, edit the agent and turn off
**Read-only root filesystem**, then restart the agent when it shows
**Restart pending**. See [All agent options](agent-options.md#read-only-root-filesystem).

## An opencode agent crash-loops after editing opencode.json

**What you see:** After you save a change to **opencode.json**, the opencode
agent goes **Degraded** with `CrashLoopBackOff`. Its logs in the **Status**
tab say the configuration is invalid, for example
`Missing key provider.llm.models.<model>.limit.output`.

**Why:** opencode checks `opencode.json` when it starts and refuses to run
with an invalid file. A common case is a per-model `limit` that sets
`context` but not `output`: opencode needs both.

**What to do:** The file is the agent's own file on its config volume, but
while opencode crash-loops nothing runs inside the agent's container, so the
**TTY** and **Bash** tabs can't reach it. Someone with `kubectl` access to the
agent's namespace (`hive-<id>`, shown on the agent page) repairs it from a
temporary pod that mounts the same volume:

1. Find the node the agent pod runs on. The config volume is usually
   `ReadWriteOnce`, so the temporary pod must run on the same node:
   ```
   kubectl get pod -n <namespace> -o wide
   ```
2. Start the temporary pod on that node, with the agent's config volume
   (`<namespace>-config`) mounted at `/mnt`:
   ```
   kubectl run -n <namespace> fix-config --image=alpine --restart=Never \
     --overrides='{"spec":{"nodeName":"<node>","containers":[{"name":"fix","image":"alpine","command":["sh","-c","sleep 600"],"volumeMounts":[{"name":"config","mountPath":"/mnt"}],"securityContext":{"allowPrivilegeEscalation":false,"runAsNonRoot":true,"runAsUser":1000,"capabilities":{"drop":["ALL"]},"seccompProfile":{"type":"RuntimeDefault"}}}],"volumes":[{"name":"config","persistentVolumeClaim":{"claimName":"<namespace>-config"}}]}}'
   ```
3. Fix the file. `/mnt/opencode.json` is the agent's
   `~/.config/opencode/opencode.json`. If a backup copy exists, restore it;
   otherwise copy a corrected file in and check it parses:
   ```
   kubectl exec -n <namespace> fix-config -- cp /mnt/opencode.json.bak /mnt/opencode.json
   # or
   kubectl cp ./opencode.json <namespace>/fix-config:/mnt/opencode.json
   kubectl exec -n <namespace> fix-config -- cat /mnt/opencode.json
   ```
4. Delete the temporary pod: `kubectl delete pod -n <namespace> fix-config`.
5. The agent starts with the fixed file at its next restart attempt. To skip
   the back-off wait, **Stop** and **Start** the agent.

To avoid this, check the file with `jq . ~/.config/opencode/opencode.json`
before restarting, and keep a backup copy (`opencode.json.bak`) next to it.
The built-in `opencode-config` skill tells opencode agents to do both. See
[opencode.json](agent-options.md#opencode-json).

## An opencode setting seems to be ignored

**What you see:** You changed an opencode setting, but the running agent
still uses a different value.

**Why:** A restored or user-created `opencode.jsonc` in the same config
directory can take precedence over AgentHive's managed `opencode.json`.
Other opencode configuration sources can also affect the effective value.

**What to do:** Inspect the effective configuration with
`opencode debug config` if the installed version supports it. Back up and
edit a conflicting `opencode.jsonc`, then save a new config if you need a
fresh snapshot. See [the opencode.jsonc conflict](agent-options.md#restore-from-saved-config).

## Every terminal tab ended at once {#every-terminal-tab-ended-at-once}

The agent's [terminal tabs](../use/agent-page.md#terminal-tabs) all run in
one container and share its memory limit. When the agents in them use more
memory together than the limit allows, the kernel kills the container, and
every tab ends. The agent's **Status** tab shows the container's last state
as `OOMKilled`, and its restart count goes up.

Raise the agent's memory limit (Edit → **Advanced → Resources**), or run
fewer tabs at once. Cluster admins can set the kubelet option
`singleProcessOOMKill: true` on nodes that support it (Kubernetes 1.32 and
later, with cgroup v2): the kernel then kills only the process that used the
most memory, so one tab ends instead of all of them.

## An agent stays in Deleting

**What you see:** An agent remains in **Deleting**, and its namespace has
not gone away.

**Why:** If AgentHive is not running, its `agenthive.io/teardown` finalizer
cannot finish cleanup, so the agent record remains while Kubernetes waits
for AgentHive to remove it.

**What to do:** If AgentHive was uninstalled or cannot run, follow [the
uninstall cleanup steps](../admin/uninstall.md) to restore
AgentHive or remove the finalizer and clean up the namespace.

## Delete is refused: deletion protection is on

**What you see:** AgentHive refuses to delete an agent because deletion
protection is enabled.

**What to do:** Turn off **Deletion protection** on the agent, then delete
it. See [Agents](../use/agents.md) for details.

## A task waits before its container starts

**What you see:** The Output tab says **Waiting for the task container to
start…** before showing the live log.

**Why:** The task waits for enabled BuildKit or registry services to become
ready before starting its instructions. This can take time while those
services start.

**What to do:** Check the task's **Status** tab for pod events and service
errors. If the wait times out, check whether the enabled BuildKit or
registry capability is healthy, then re-run the task. See
[Tasks](../use/tasks.md#task-agents).

## Docker build fails with a user-namespace error

**What you see:** The BuildKit daemon reports a user-namespace error and
Docker builds do not start.

**Why:** The cluster does not support Kubernetes pod user namespaces, or its
runtime does not enable them for the BuildKit daemon.

**What to do:** Ask an administrator to turn off **Pod user namespace** in
fleet settings, then retry the build. This setting requires Kubernetes 1.33
or newer and runtime support when enabled. See
[The Harness page](../admin/harness-page.md#buildkit-isolation).

## An agent cannot reach a service after enabling Restricted egress

**What you see:** An agent with egress enabled shows **Restricted** but
cannot connect to a service it used to reach (an LLM API, a git remote,
an internal registry).

**Why:** Under **Restricted**, agents can only reach destinations allowed
by their presets and their capability's internal connections. A service
that was reachable before needs a matching preset rule.

**What to do:** Check which presets the agent has. If none allow the
destination, create or edit a preset to add the required rule (an IP
range, a namespace selector, or a host name on Cilium), and attach it to
the agent. See [Agent egress presets](../admin/network.md#agent-egress-presets).

## Docker build stops at "failed to authorize" under Restricted egress

**What you see:** under **Restricted** agent egress, `buildctl build`
fails while resolving a base image, with `failed to authorize` or a
deadline exceeded, even though the agent's build egress allows the
registry.

**Why:** BuildKit's client in the agent fetches the registry token; only
the image download goes through buildkitd. The agent's own presets don't
allow the registry's token server.

**What to do:** add a preset that allows the token server to the
**agent's** presets, for Docker Hub `auth.docker.io` on TCP 443. See
[Build egress](../use/capabilities/docker-build.md#build-egress).

## An egress preset shows Invalid

**What you see:** a preset on the Network page is marked **Invalid**, and
agents can't select it.

**Why:** the preset has host-name rules, and AgentHive didn't find Cilium
in the cluster (host names need Cilium).

**What to do:** remove the host names from the preset, or install
Cilium. Agents that already use the preset keep their other rules. See
[Agent egress presets](../admin/network.md#agent-egress-presets).

## AgentHive stays "not ready" at startup

**What you see:** The AgentHive pod is running but the readiness probe
fails (the `/readyz` endpoint returns 503). The logs show retry messages
like `connecting to the Kubernetes API: dial tcp: connection refused
(retrying in 1s)`. The UI is not available.

**Why:** The Kubernetes API is unreachable or very slow during startup.
Common causes are a slow etcd disk, API server restart, or network
issues between the AgentHive pod and the API server. Since v0.10.6,
AgentHive retries startup steps with a growing delay (1 s up to 15 s)
and keeps the liveness probe responding, so the pod is not restarted
while it waits. Before v0.10.6, it would exit immediately on the first
error and restart in a loop.

**What to do:** Check the Kubernetes API server health. If etcd is slow
(single disk writes taking several seconds), AgentHive's logs will show
retry messages — let it finish starting rather than killing the pod. If
the API stays unreachable for over two minutes (cumulative back-off
delay), check etcd disk latency and node health.

### AgentHive waits after an unclean restart

**What you see:** After a crash or OOM kill, the new pod's logs are
silent for up to 60 seconds, then startup continues normally. The
readiness probe fails during this wait.

**Why:** The leader election lock (60-second lease) from the crashed
process has not expired yet. The new process must wait for the old lock
to expire before it can become leader and start serving. This is normal
behavior.

**What to do:** Nothing. Let it finish; the pod starts normally once the
lock expires (up to 60 seconds).

### AgentHive exits with "leader election lost"

**What you see:** A running process's log shows
`AgentInstance controller stopped: leader election lost` and the process
exits. Kubernetes restarts it.

**Why:** The process lost its leader election lease — this only happens
if the lease could not be renewed within the renew deadline (40 seconds).
A slow Kubernetes API that blocks renew requests for more than 40 seconds
causes this. With the default timings (60-second lease, 40-second renew
deadline), a 30-second API outage is not enough to trigger it.

**What to do:** Check the Kubernetes API server health and etcd disk
latency. AgentHive starts again by itself once the API answers.
