# Upgrade notes by version

Versions without an entry need no action.

Extra steps and changes for particular versions, newest first. Read every entry
between the version you run and the one you're upgrading to. The [release
notes](https://github.com/vadimzharov/agenthive/releases) have the full list for
each release. For the upgrade itself, see [Upgrade AgentHive](upgrade.md).

The egress proxy is off by default. Installing or upgrading AgentHive does not
switch existing agents; an administrator must install the proxy and choose a
non-off mode in **Settings → Network** before agents use it.

**You must stop on the way in two cases.** If both apply, make both stops:

- **From v0.6.7 or older to v0.7.0 or newer, with agents:** upgrade to v0.6.8 first. See
  [v0.7.0](#v070).
- **From v0.3.x or older:** upgrade to v0.4.0 first. See [v0.4.0](#v040).

## v0.11.1 {#v0111}

- **Sandbox egress guard.** A `ValidatingAdmissionPolicy` (requires
  Kubernetes 1.30+) now prevents agents with the Kubernetes sandbox
  capability from creating egress NetworkPolicies in their sandbox
  namespace when egress is Restricted. AgentHive also removes egress
  rules from unmanaged NetworkPolicies the agent previously created in
  its sandbox namespace. Egress-only policies are deleted; policies with
  both ingress and egress keep their ingress rules. Before upgrading,
  list all NetworkPolicies in a sandbox namespace:
  ```
  kubectl get networkpolicies -n <sandbox-namespace>
  ```
  CiliumNetworkPolicies that an agent created earlier are left in place
  with a logged warning. List them with:
  ```
  kubectl get ciliumnetworkpolicies -n <sandbox-namespace>
  ```
  On clusters older than 1.30, a warning appears during `helm upgrade`.
  Avoid giving the Kubernetes sandbox capability to agents that need
  Restricted egress.
- **Sandbox permission sets** that grant write access to `cilium.io`,
  `crd.projectcalico.org` or `projectcalico.org` resources are now
  refused when saving a permission set. Existing saved sets continue to
  work; the admission policy covers them at runtime.

## v0.11.0 {#v0110}

- **Teams needs Chat.** Agents can now be in a [team](../use/teams.md) and ask each
  other. The **Teams** page appears when Chat is on (`chat.enabled: true` in the
  Helm chart, with sign-in on). It has no switch of its own. With Chat off,
  nothing changes.
- **Update and restart your agents** before they can talk to a team: agents
  created before v0.11.0 have an older `ah` command. Use **Update** with **Also
  restart** selected. The **Teams** page shows which ones.
- **No way back for the chat database.** The chat service changes its database
  when it starts. An older AgentHive version can't open it afterwards. If you may
  have to go back, make a [backup](backup-and-restore.md) or a snapshot of the
  `agenthive-chat` volume first.
- The chart adds the resource `teams.agenthive.io` and gives AgentHive the right
  to use it. If you manage AgentHive's Kubernetes Role yourself, add `teams` to
  the resources of the API group `agenthive.io`.

## v0.10.10 {#v01010}

- The limit of the [temporary home folder](../reference/storage.md#home-folder)
  is now 10Gi instead of 2Gi, and can be changed in **Settings → Storage** and
  for each agent. Existing agents get it with **Update**, then **Restart**. The
  limit uses disk on the agent's node only as files are written; choose a lower
  value if your nodes have little free disk.
- Go and npm now keep their caches on the agent's Data volume instead of in the
  home folder, also after **Update** and **Restart**. If an agent's Data volume
  is nearly full, make it larger first. An agent's own `GOPATH`, `GOMODCACHE`,
  `GOCACHE` or `NPM_CONFIG_CACHE` environment variable still wins.
- A Codex agent that crash-loops with `can't remove ... SKILL.md: Permission
  denied` after a capability was removed starts again with **Update**, then
  **Restart**.
- If you raised the task handoff size above 8 KiB, longer handoffs are now
  accepted. Before, they were reported as invalid.

## v0.10.9 {#v0109}

- With **Chat** on, the chat service upgrades its database when it starts.
  v0.10.8 can't use it afterward. If you might go back, make a
  [backup](backup-and-restore.md) with the chat history before you upgrade.
- Owners can now write to their own agents with **Chat**, on the Chat page and
  in Telegram. Each message starts an unattended run with everything the agent
  has access to. See [What a message in Chat can do](../reference/security.md#chat-service).
  Admins can limit the runs in **Settings → Chat**.
- `ah` 1.2.0: agents with `ah` show **Update available**. Use **Update**, then
  **Restart**. Conversations work without it, but an agent that asks you
  something in one might keep waiting instead of ending its run.
- In v0.10.8, agents with **Chat** but without **AgentHive access** lost their
  connection to AgentHive whenever AgentHive restarted: `ah ask owner` failed
  with `unauthorized`. v0.10.9 reconnects them when it starts. Nothing to do.

## v0.10.8 {#v0108}

- **Chat** is off by default. Turning it on (`chat.enabled`) creates a 1 GiB
  volume claim, which stays when you turn Chat off again. See
  [Set up Chat](chat.md). Nothing to do when you leave it off.
- `ah` now has its own version, 1.1.0, separate from the AgentHive version.
  Agents with `ah` show **Update available**: use **Update**, then **Restart**.
- Chat needs the built-in agent definitions of this release. A definition
  edited on the **Harness** page keeps your version: reset it to the built-in
  one, or its agents can ask questions but aren't continued with the answer.

## v0.10.7 {#v0107}

- Only agents with AgentHive access report the end of a task run, so AgentHive
  notices it within about a second. In v0.10.7, existing agents do not show
  **Update available** for this change. To apply it, **Edit** the agent,
  save it, then **Restart** it; until then AgentHive checks every 5 seconds,
  as before.
- The chart adds `instanceDefaults.toolsDeliveryMode`, which controls how the
  toolbox and runtime images reach new agents. It defaults to `copy`, which
  works on every cluster. Set it to `image-volume` only when the Kubernetes API
  server and the container runtime on the nodes support image volumes; see
  [Toolbox delivery for new agents](install.md#toolbox-delivery-for-new-agents).
  Existing agents keep their saved delivery mode; no migration is needed.

## v0.10.6 {#v0106}

- The AgentHive runtime image no longer includes the Claude Code and Codex
  CLI copies at `/opt/agent-runtime/claude-cli` and
  `/opt/agent-runtime/codex-cli` (or under
  `/mnt/agent-runtime-image/`). Custom agent definitions, recipes or scripts
  that use those paths must install the CLI through the definition instead.
- AgentHive retries temporary Kubernetes API failures during startup. After
  an unclean exit, the next start can wait up to 60 seconds for the previous
  leader lock to expire.
- Existing agents get the gentler runtime and toolbox file copy with their
  next **Update**. It needs the runtime and toolbox images shipped with this
  release. Older or your own images without `gtar` are copied as before.
- If the **TTY** tab of an agent with the **Minimal** or **Kubernetes**
  toolbox shows an error about `libpcre2`, **Update** the agent and restart it.
- Agents with **Web share** get the corrected skill text with their next
  **Update** and a restart. A built-in **Web share** definition edited by an
  admin keeps its text until it is reset in **Harness → Catalog → Web share**.

## v0.10.5 {#v0105}

AgentHive's UI and built-in docs can no longer be shown in a frame on a page
with another hostname. If you embed them in a portal or dashboard, link to
them instead. Nothing changes for agents' pages or for the API.

## v0.10.4 {#v0104}

- If you saved a code-server image on the Harness page, change it to
  `v0.1.3` to use AgentHive sign-in. Running agents use the new image after
  their next update and restart.
- After switching a running IDE between Password and AgentHive sign-in,
  restart the agent. Until then, the IDE URL shows an error page after
  switching to AgentHive sign-in.
- A built-in **Web share** definition edited by an admin keeps its edits and
  has no AgentHive sign-in until it is reset in **Harness → Catalog → Web
  share**.
- The capability name `agent` is reserved.

## v0.10.2: Extension surfaces inside AgentHive {#v0102}

The web share (and any extension surface with `proxy: true` in its
definition) now has a tab on the [agent's page](../use/agent-page.md).
The tab shows the share's content in a sandboxed iframe proxied through
AgentHive, so no surface password is needed — access follows AgentHive's
own authorization. Pages that use absolute links (like `/style.css`)
won't load in the tab; use the external URL for those.

Agents with the web share enabled need one **Update** for the new Service
to appear (proxy surfaces now create a Service even without an external
URL).

## v0.10.2: toolbox catalog following {#v0102-toolbox-follow}

New agents follow their selected toolbox catalog image, or the default image
at creation. Existing agents remain pinned to their current toolbox version.
To make an existing agent follow a catalog entry, select **Move agents to
another toolbox image** on the Harness page. Pin an agent's current version
with **Pin this exact version**. Removing an image is blocked while any agent
still follows it.

## v0.10.0: AgentHive sign-in for Terminal and Browser URLs {#v0100}

Existing URLs keep Password mode. New installs default new Terminal and
Browser URLs to AgentHive sign-in; upgraded installs default to Password.
Admins can change the default in **Settings → Hostnames and routing →
Protection for new URLs**. Users who need to access an address from scripts
must leave that URL in Password mode.

AgentHive sign-in needs a public HTTPS URL and an authentication mode other
than `none`. Sessions last one hour. Signing out ends agent URL access within
an hour; an open terminal connection can last up to 12 hours. Restarting
AgentHive closes open connections.

## v0.10.0: OpenCode 2.x and session backups {#v0100-opencode}

The built-in OpenCode definition now uses 2.6.7. New persistent agents use
`opencode serve` for the web UI. An existing agent can show **Update
available** when its definition renders a new image. Update, saving an edit,
or starting a stopped agent applies that image.
If a 1.x agent is stopped before that change is applied, **Start**, **Edit**
and **Update** keep warning about the move until a 2.x agent container has
actually started. Restart starts an updated agent.

OpenCode 2.x keeps existing 1.x sessions and migrates its session data in
place. The migration is one way: if you later return to 1.x, sessions created
on 2.x are unavailable there. Make a full agent backup before crossing from
1.x to 2.x. To stay on 1.x, set the OpenCode image on **Harness → Agents** to
`ghcr.io/anomalyco/opencode:1.19.6` before updating agents. To go back after a
move, temporarily set the Harness OpenCode image to
`ghcr.io/anomalyco/opencode:1.19.6`, create a new agent from the 1.x full-agent
backup, set that restored agent's **Agent image** repository and tag to
`ghcr.io/anomalyco/opencode:1.19.6`, then immediately restore the Harness
default to 2.6.7. While the Harness default is 1.19.6, any other agent that
follows the default and is re-rendered and restarted can move to 1.x; schedule
the restore for a quiet window and avoid updating, saving edits to, or starting
those agents until the default is back at 2.6.7. Agents with their own image
pin are unaffected. After the default is restored, only the new agent stays on
1.19.6.

An OpenCode definition edited by an admin keeps its own command when built-in
definitions are upgraded. If it still starts `opencode web`, edit it to use
`opencode serve` or reset it to the built-in definition before moving agents
to 2.x. OpenCode 1.x also supports `opencode serve`.

OpenCode 2.x picks the starting model differently. When `opencode.json` has no
`model`, 1.x started on a provider configured in that file; 2.x continues with
the last session's model and, without one, can start on OpenCode's public free
models. AgentHive now adds a `model` for new agents that configure a provider
with a model list. It doesn't change the file of existing agents or in saved
configs and backups. Before you move such an agent to 2.x, or create one from a
saved config, set `"model": "<provider>/<model>"` in its `opencode.json`.

## v0.9.6: AGENTHIVE_API_KEY removed from agent pods {#v096}

Agent pods no longer receive `AGENTHIVE_API_KEY`. Prompts and scripts in an agent
pod that used the variable should use `ah` or read the instance key from
`/etc/agenthive/access/api-key`. Local use of `AGENTHIVE_API_KEY` is unchanged.

Existing agents keep the variable until they are re-rendered: choose **Update**
(or edit and save the agent), then **Restart**. A Restart alone doesn't re-render
the agent (see [Upgrading
AgentHive](../concepts/agent-lifecycle.md#4-upgrading-agenthive)).

## v0.9.4: storage class of code-server volumes {#v094}

Before v0.9.4 the code-server IDE volume (`<agent namespace>-code-server-data`)
ignored the storage class set on the **Settings** page and was created on the
cluster's default class. v0.9.4 gives it the agent's class, but Kubernetes can't
change the class of an existing claim, so an affected agent fails its next Update
with `spec is immutable` until the claim is re-created. Run
[`hack/migrate-1170-code-server-pvc-class.sh`](https://github.com/vadimzharov/agenthive/blob/main/hack/migrate-1170-code-server-pvc-class.sh)
once: without arguments it lists the affected agents, and with `--apply` it
re-creates their claims. Running agents are stopped and started again, stopped
agents stay stopped. **The IDE data on those volumes (settings, extensions, files
in the IDE's home) is lost.** It needs `kubectl`, `curl` and `jq`,
`AGENTHIVE_URL`, and an administrator's `AGENTHIVE_API_KEY` unless sign-in is off.
Installs with no storage class on the **Settings** page, or whose default class is
that class, have nothing to change.

## v0.8.5: agent resource defaults {#v085}

A one-time migration moves built-in agent definitions that differ from their
shipped version only in resource values into **Settings → Agent resources**, then
restores the shipped definition. Definitions with other edits stay unchanged; copy
their resource values to that Settings page, then select **Reset to built-in** on
the **Harness → Agents** tab. Existing agents keep their saved per-agent resource
values as overrides. Clearing a field in the edit dialog makes that agent follow
the fleet default. Fleet CPU limits can affect an older agent until it is
re-rendered; resource changes then appear as **Update available**.

## v0.8.4: egress presets {#v084}

The first upgrade that includes egress presets adds the **EgressPreset** CRD and
seeds two built-in presets (**Internet only**, **Unrestricted**), both Optional.
The **Network** page gains the **Agent egress** switch (Open by default) and the
**Egress presets** section. Existing agents are unaffected: the switch starts on
**Open**, so no egress policies are applied until an admin switches to
**Restricted**.

The AgentHive role gets access to `agenthive.io/egresspresets`. If you manage the
chart's RBAC yourself, add it, or the presets are not created.

## v0.8.3: built-in templates and toolbox images {#v083}

The first upgrade that includes built-in templates adds four templates
(**Developer**, **Orchestrator**, **K8s triage**, **AgentHive helper**). Each
upgrade updates built-in templates that you haven't edited. An edited template
stays as it is and shows **New default** on the Templates page. A hidden template
remains hidden after an upgrade. If your users shouldn't see a built-in template,
hide it on the **Templates** page.

The AgentHive role gets access to `agenttemplates/status`. If you manage the
chart's RBAC yourself, add it, or the templates aren't created.

**Toolbox images.** A new install gets **Developer**, **Minimal**, and
**Kubernetes**, with **Developer** as the default. On an existing install,
**Minimal** and **Kubernetes** are added once; the current default is kept, and a
shipped entry deleted by an administrator is not added again. The two added images
are pulled from GHCR. If the cluster uses a registry mirror, mirror both images
too, or delete their entries on the Harness page.

## v0.7.7 and v0.7.2: network policy settings {#network-policy-setting}

Since v0.7.2 the network policy is a live setting on the Settings page. The first
start of v0.7.2 or later stores it from `networkPolicy.mode` and
`networkPolicy.ingressFrom`; from then on the stored setting wins. Change it on
the Settings page, not in chart values.

v0.7.7 removed `networkPolicy.exposedPorts` and
`networkPolicy.ciliumGatewayIngress`. Their old defaults (`open` and `auto`) are
accepted and ignored, so `--reuse-values` upgrades keep working. Any other value
makes Helm fail the upgrade and keep the current release unchanged: check your
values with `helm get values agenthive -n <ns>` and delete those keys before
upgrading. An install that has run v0.7.2 or later already has its mode stored and
needs no replacement value. When upgrading from before v0.7.2, set
`networkPolicy.mode` to `open`, `restricted` or `restricted-cilium`; the removed
values are no longer translated.

## v0.7.1: auth.networkPolicy {#v071}

If your values set `auth.networkPolicy.enabled: true` with `auth.mode: local` or
`none`, remove the setting or set it to `false`. The chart now accepts this
setting only with `auth.mode: proxy` and otherwise stops the upgrade with an
error.

## v0.7.0: volume migration {#v070}

If your installation has agents, upgrade to v0.6.8 or v0.6.9 first and let its
capability migration finish before upgrading to v0.7.0. Back up the AgentInstances
before that migration: `kubectl get agi -A -o yaml > agi-backup.yaml`. Keep it as
a record of each agent's settings: releases before v0.8.5 can delete running
agents when records are re-created from it (see [AgentInstance
records](backup-and-restore.md#agentinstance-backup)). v0.6.8 writes the
`agenthive-capability-migration` completion marker after its migration. Without
the marker, the v0.7.0 chart refuses to render the CRD change, and the AgentHive
pod refuses to start. Fresh installs and installs with no AgentInstances are
exempt; v0.7.0 writes the marker at startup.

After the control plane upgrade, every existing persistent agent shows **Update
available** with **Volumes need migrating**. Use **Update** or **Update all** to
adopt its existing PVCs as standalone claims. The volumes and data are kept and
the pod keeps running during migration; the agent then shows **Restart pending**.
Task agents are unaffected. Once an agent's volumes have migrated, rolling
AgentHive back below v0.7.0 is unsupported: roll forward. Releases before v0.8.5
can delete agents when records are re-created from the pre-upgrade AgentInstance
backup (see [AgentInstance records](backup-and-restore.md#agentinstance-backup)).

## v0.5.2: auth.mode is required {#v052}

Upgrading from v0.5.1 or earlier requires `auth.mode` to be set. If your values
file doesn't include it, add `auth.mode: none` or pass `--set auth.mode=none` on
the command line. Without it, the chart will fail to render.

## v0.4.0: agent records become AgentInstance resources {#v040}

v0.4.0 moved each instance's record from its `instance-<name>` Kubernetes
ConfigMap into an `AgentInstance` on its first start (same ID and namespace; no
pod restarts), logging `store: migrated instance ...` per instance, and kept the
ConfigMaps as its rollback path. **Releases after v0.4.0 can't do that
migration**: from an older version, upgrade to v0.4.0 first, check that `kubectl
-n agenthive get agentinstances` lists every instance, then upgrade further. Later
releases delete the migrated ConfigMaps on their first start (`store: deleted old
instance record ...`). If they find a record that was never migrated, they don't
start (the pod crash-loops), change nothing, and name the records in the log.

## v0.3.0: agents move to new namespaces {#v030}

Agents created before v0.3.0 keep running but are no longer managed (they
disappear from the UI and API) until they're moved to their new `hive-<id>`
namespaces. Hand
[`agentic-migrate-v0.3.md`](https://github.com/vadimzharov/agenthive/blob/main/agentic-migrate-v0.3.md)
to your agent right after the upgrade; it migrates them one at a time, keeping
logins, session history, files and hostnames.

## After v0.1.0: upgrades on clusters with several nodes {#v010}

Chart versions after 0.1.0 stop the old AgentHive pod before they start the new
one, because its saved-configs volume can only be attached to one node at a time
([#50](https://github.com/vadimzharov/agenthive/issues/50)). This already applies
to the upgrade that installs such a version, so no workaround is needed. A
`Multi-Attach error` event for a few seconds while the old pod shuts down is
normal.

Only chart **0.1.0** can hang on a multi-node cluster (the new pod waits for the
volume, the old pod never stops). If you're installing or upgrading to 0.1.0
itself, switch the Kubernetes Deployment to `Recreate` first, or while it's stuck:

```sh
kubectl -n agenthive patch deploy agenthive --type merge \
  -p '{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}'
```

**If you applied that `kubectl patch` and use Helm 4:** Helm 4 installs with
server-side apply by default (`helm get metadata agenthive -n agenthive` shows
`APPLY_METHOD: server-side apply`). Then the next upgrade fails with `conflict
with "kubectl-patch" … .spec.strategy.type`, because the patch now owns that
field. Run that one upgrade with `--force-conflicts`; later upgrades don't need
it. Helm 3 (no `APPLY_METHOD` line) and Helm 4 client-side apply aren't affected.
