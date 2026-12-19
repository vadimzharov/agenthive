# Settings

The **Settings** page (admins only) holds fleet-wide settings.

### Backup and restore {#backup-and-restore}

The **Backup and restore** tile (at the top of Settings) lets an administrator download an encrypted file with AgentHive's configuration — settings, users, credentials, definitions, templates, webhooks and the list of agents — and restore it into a new, empty install. Agents' volumes are not included; back those up per agent.

**Back up AgentHive** opens a dialog with two options:

- **Include secret values** (on by default): credential values, password hashes of local users, API keys and webhook secrets. Without them, restored credentials need their values entered again, and local users and API keys don't come back. This option is disabled when `auth.mode: none` (everyone is an admin, so the file could be made by anyone) or when the chart value `backup.ui.secretValues` is `false`.
- **Include saved configs**: the files on the saved-configs volume. They can contain sign-ins and session history.

The passphrase is generated (with **Generate**) or typed, and must be saved before the download proceeds. Without the passphrase the file can't be opened. AgentHive doesn't store it. After the download, the tile shows what's in the file and any warnings from the manifest (unknown objects, broken references).

**Restore from a backup** is only available on a new, empty install. On a working install it is unavailable with a list of what was found and a link to the recovery guide. The restore dialog walks through:

1. **Upload**: choose the encrypted file and enter its passphrase. The file is kept encrypted for 24 hours.
2. **Preview**: what happens to each agent (connected, not deployed, or on hold), storage classes that need a replacement, the option to leave out API keys, and other differences between the backup and this install.
3. **Confirm**: a summary of choices, and a warning that the admin will sign in again with a password from the backup. AgentHive restarts during the restore.
4. **Restore**: the objects are written and AgentHive exits so that Kubernetes restarts it.
5. **Report**: what was restored, what needs attention (agents on hold, not deployed agents), and a **Dismiss** button.

An incomplete restore (some objects failed) shows a red banner on every page for every user, with the failed objects and their reasons. An admin can fix the cause and finish the restore with the same file.

While a restore runs, a banner shows on every page for every user with the current step and progress. Changes to AgentHive are refused with a 503 response. Agents keep running.

#### Recovery from a lost cluster {#recovery}

To recover from a lost cluster or control plane: install AgentHive again on the new cluster (a fresh `helm install`), then use **Restore from a backup** on the Settings page. Agents whose namespaces survived (for example from a persistent volume) are connected again without a restart. Others are restored as **Not deployed** — their owners or an admin can start them.

### Agent quota

The **Agent quota** tile sets a default number of active agents per user and
optional owner-specific overrides. Leave a limit blank for unlimited; `0`
prevents new creates. Admins are never limited, and quotas are off when
`auth.mode: none`. Persistent agents count even when failed; finished task
agents and agents being deleted do not. Lowering a limit below current usage
does not change existing agents, but the owner's next create is rejected
until usage falls below the limit. Ownership transfers are not blocked by the
target owner's quota. Limits apply on the server to every create path,
including templates, children and webhook deliveries. The **Usage** table
shows an **unowned (from auth.mode: none)** row when agents exist under the
`none:` pseudo-owner (left over from a previous `auth.mode: none` period);
the row is hidden when no such agents remain. The owner suggestions for
adding a quota override never offer `none:` since nobody can sign in as it.

![Settings page](../images/settings.png)

- **Agent images** and **Agent resources**: fleet defaults for each agent
  definition. Resource values can be set independently for CPU request,
  memory request, CPU limit and memory limit. Empty values fall through to
  the definition's resource values. Deleted definitions with saved resources
  remain listed until an admin selects **Remove**.

  ![Settings → Agent resources tile](../images/settings-agent-resources.png)

- **Task handoff size**: maximum Markdown report size for tasks started
  afterward. Choose 8 KiB (the default) or 16 KiB. An oversized report is
  marked invalid and its body is not shown.

  ![Task handoff size control with the 8 KiB option selected](../images/settings-task-handoff.png)
- **Storage**: the StorageClass for new agents' volumes.
- **Default PVC sizes**: the config, data and workspace volume sizes new
   agents get when the create dialog leaves them empty (10Gi, 40Gi and 40Gi
   out of the box). **Temporary workspace size** is the default for task
   agents that choose a temporary workspace (10Gi out of the box). Existing
   agents keep their sizes.
- **Domain**: new agents get their default hostnames on it
  (`hive-<id>-ui.<domain>` and so on).
- **Routing**: whether agent URLs use Gateway API HTTPRoutes (and which
  Gateway) or Ingress, plus extra labels and annotations for every route.
- **LLM gateway endpoints**: named LLM gateways (LiteLLM or any
  OpenAI/Anthropic-compatible proxy) the create dialog can fill in.
- **Node scheduling**: controls whether users can set node selectors and
  tolerations on agents. See [Node scheduling](#node-scheduling) for how
  turning it off affects existing agents.
- **User field gating**: controls which agent fields
  non-admin users may set. Toggles for hostname overrides, buildkit, and
  the k8s sandbox. A runtime-class allowlist with a default. All switches
  default to off — non-admins can only use defaults and de-escalate
  existing gated fields until an admin turns them on. See
  [Field gating](users-and-access.md#field-gating-for-non-admin-users).
- **Network policy**: who can reach agents' UI ports (open, restricted,
  or restricted with Cilium) and the ingress peers allowed in. A save
  applies to every existing agent, sandbox and capability namespace at
  once. With `auth.mode: none`, the restricted modes are ignored and the
  effective mode stays open. See [Network isolation](network.md) and the
  **Network** page for agent egress presets.

  ![The Network policy tile in Restricted mode with no peers, showing the no-peers warning and the auth.mode none notice](../images/settings-network-policy.png)

- **Internal TLS**: status of AgentHive's in-cluster HTTPS certificate: its
  source (built-in or cert-manager), readiness, fingerprints, transition
  phase and times. For the built-in source, the tile also shows the CA
  expiry and automatic rotation date, and lets administrators start a CA
  rotation. When a rotation has switched the serving certificate (phase
  `retiring`), a **Retire old CA now** button removes the old CA from every
  agent's trust bundle immediately; programs that haven't re-read the CA
  file since the switch will fail TLS until they reload it. The tile never
  displays certificate or key data. See
  [In-cluster HTTPS](../reference/security.md#in-cluster-https).

  ![The Internal TLS tile for the built-in certificate: ready, stable, with the CA fingerprints](../images/settings-internal-tls.png)

### Agent metrics {#agent-metrics}

The read-only **Agent metrics** tile reports whether collection is on, its source, interval and seven-day retention. When enabled, it also shows availability and its reason, the last collection and cleanup, and usage of the backing filesystem for the metrics volume. The tile refreshes every 30 seconds. Configure collection in the AgentHive Helm chart with `metrics.*`; the tile links to the installation steps. Non-admin users do not see this admin status information.

![The Agent metrics tile showing collection status, interval, retention, and volume use](../images/settings-agent-metrics.png)

- **Owners**: every identity that owns agents, credentials, repositories
  or saved configs, with counts, and the name/email it last signed in
  with. Identities nobody can sign in as under the current `auth.mode`
  are marked. **Move to…** moves everything one identity owns to another
  (preview first) -- the step after switching `auth.mode`, see
  [Switching auth.mode](sign-in.md#switching-authmode).

Changes to defaults affect new agents. Routing, sandbox quota, capability images, and node scheduling reach an existing agent on its next edit or update.

### Node scheduling {#node-scheduling}

The **Node scheduling** tile controls whether users can choose node labels and tolerations in the agent dialog. The toggle is off by default. Turning it off does not restart agents. Agents that still have these values show **Update available** and keep running until someone edits or updates them; that operation removes the values.

![The Node scheduling setting enabled](../images/settings-node-scheduling.png)
