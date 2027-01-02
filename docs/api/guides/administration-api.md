# Administration API

## Back up AgentHive

Admins can create an encrypted control-plane backup with `POST /api/backups`.
The response contains a one-time `downloadUrl` and its `expiresAt`. The link
works for the same signed-in admin once, within 60 seconds. Both routes are
audited as sensitive requests, and API keys are refused regardless of scope.

Both routes need an admin's sign-in, not an API key. With local accounts,
sign in with `curl` and keep the session cookie. With OIDC or a proxy, call
the routes through a signed-in session the same way the UI does.

The passphrase must have at least 16 characters. Keep it in a file apart
from the archive: you need it to restore. The server keeps it in memory only,
until the link is used or expires. For example, with the passphrase in
`/secure/backup-passphrase`:

```sh
JAR=$(mktemp)
jq -n --arg u admin --rawfile p /secure/admin-password '{username:$u,password:($p|rtrimstr("\n"))}' \
  | curl -fsS -c "$JAR" -H 'Content-Type: application/json' --data @- "$AGENTHIVE_URL/api/auth/login" >/dev/null
LINK=$(jq -n --rawfile p /secure/backup-passphrase \
    '{passphrase:($p|rtrimstr("\n")),includeSecretValues:false,includeSavedConfigs:false}' \
  | curl -fsS -b "$JAR" -H 'Content-Type: application/json' --data @- "$AGENTHIVE_URL/api/backups" \
  | jq -r .downloadUrl)
curl -fsS -b "$JAR" "$AGENTHIVE_URL$LINK" -o agenthive-backup.tar.gz.age
rm -f "$JAR"
```

If the download stops midway, the server closes the connection and `curl`
exits with an error: delete the partial file. Check a backup with
`agenthive backup inspect --passphrase-file /secure/backup-passphrase
agenthive-backup.tar.gz.age`.

Set `includeSavedConfigs` to `true` to include saved agent login and session
files. They may contain sensitive data. Secret values can be included only
when authentication is enabled and `backup.ui.secretValues` is `true`; this
option is disabled in `auth.mode: none` because everyone who reaches the API
is an administrator. The command-line backup has separate controls and is not
affected by this chart value.

**Check backup options:** `GET /api/backups/options` (admin, sign-in required)
returns `{"secretValues": true, "reason": ""}` when secret values can be
included, or `{"secretValues": false, "reason": "authModeNone"}` /
`{"secretValues": false, "reason": "turnedOffByChart"}` when they can't.
API keys are refused. This lets a client decide whether to offer the
secret-values option before calling `POST /api/backups`.

## Restore status (all users) {#restore-status}

`GET /api/restore-status` returns a lightweight restore status for every
signed-in user (not agent keys). The response has `active` (bool), and
when active: `phase`, `startedAt`, `written` (count of objects successfully
written), and `total` (total objects). No object names or error details are
included. This route is exempt from the 503 block during a restore, so it
keeps answering while everything else is paused.

## Restore AgentHive

A restore works on an empty install only: no agents, credentials, custom
skills, or templates and definitions other than the built-ins. Only a
signed-in admin can restore (or anyone with `auth.mode: none`): API keys are
refused, whatever their scope. Sign in as in
[Back up AgentHive](#back-up-agenthive) and keep the cookie jar in `$JAR`.

1. **Upload** the file as `application/octet-stream`, at most 512 MiB. It is
   stored still encrypted in a hidden directory on the saved-configs volume.
   The response gives its `id`, `size` and `sha256`. There is one upload at
   a time: a second one gets `409` until the first is discarded
   (`DELETE /api/restores/{id}`) or restored. An upload is deleted after a
   successful restore, or after 24 hours.

    ```sh
    ID=$(curl -fsS -b "$JAR" -H 'Content-Type: application/octet-stream' \
      --data-binary @agenthive-backup.tar.gz.age "$AGENTHIVE_URL/api/restores" | jq -r .id)
    ```

2. **Preview** with the passphrase. AgentHive reads and checks the whole file
   and changes nothing. The response has the `plan` (counts, each agent's
   outcome, what makes the install non-empty in `found`, storage classes
   without a replacement, other differences), the saved configs in the file,
   and a `planChecksum`. A wrong passphrase or a damaged file gets `400`.
   Choices go in the same body: `leaveOutApiKeys`, and
   `storageClassReplacements` (a map from a storage class the cluster lacks
   to the one to use).

    ```sh
    jq -n --rawfile p /secure/backup-passphrase '{passphrase:($p|rtrimstr("\n"))}' \
      | curl -fsS -b "$JAR" -H 'Content-Type: application/json' --data @- \
        "$AGENTHIVE_URL/api/restores/$ID/preview" > preview.json
    ```

3. **Apply** with the same passphrase and choices, and the preview's
   `planChecksum`. `202` means the restore started. `409` means it can't:
   the cluster or the choices changed since the preview (preview again), the
   install isn't empty (the message lists what was found), a storage class
   has no replacement, or a restore is already running or written.

    ```sh
    jq -n --rawfile p /secure/backup-passphrase --slurpfile v preview.json \
        '{passphrase:($p|rtrimstr("\n")), planChecksum:$v[0].planChecksum}' \
      | curl -fsS -b "$JAR" -H 'Content-Type: application/json' --data @- \
        "$AGENTHIVE_URL/api/restores/$ID/apply"
    ```

4. **Wait.** AgentHive copies the saved configs (an existing file with the
   same name is kept and reported), writes the objects, then exits, and
   Kubernetes starts it again. After the restart it connects the agents.
   `GET /api/restores/current` shows the `restore` state: its `phase`
   (`writing`, `incomplete`, `restart`, `connecting`, `done`), counts and
   the report. `error` shows why an apply that started has failed.
5. **Sign in again** after the restart. With local accounts, use a password
   from the backup if it includes secret values; otherwise the new install's
   admin account is kept.
6. **Dismiss** the report when you've read it: `DELETE /api/restores/current`.
   A restore that isn't `done` can't be dismissed (`409`).

While a restore is writing, incomplete, or waiting to connect its agents,
every changing request gets `503` with the reason and `Retry-After: 30`, and
so do webhook deliveries. Reads, sign-in, sign-out and the restore routes
keep working. If writing fails, the state stays `incomplete` and the install
stays blocked: fix the cause and apply the same file again, which continues
where it stopped.

## Agent quotas

Admins read and replace fleet quota settings with `GET /api/settings/agent-quota`
and `PUT /api/settings/agent-quota`. The body has `defaultLimit` and an
`overrides` object keyed by effective owner subject; a `null` limit means
unlimited. For example:

```sh
curl -X PUT "$AGENTHIVE_URL/api/settings/agent-quota" \\
  -H "Authorization: Bearer $AGENTHIVE_API_KEY" \\
  -H 'Content-Type: application/json' \\
  -d '{"defaultLimit":5,"overrides":{"local:alice":null}}'
```

`GET /api/owners` includes `agentsUsed` and `agentLimit` for each owner;
`agentLimit: null` means unlimited. Admins have `role: "admin"` and are
never limited; the field is left out for everyone else.

## Agent definitions

`GET /api/agent-definitions` returns a bare JSON array of valid agent definitions for any signed-in user. Each item contains only catalog metadata (`name`, `agentType`, `displayName`, `hiveLabel`, `summary`, optional `hint`, `icon`, and `modes`), a safe install summary, and resource defaults. Invalid definitions are omitted. The response never includes templates, setup scripts, or file contents. `AgentInstance.spec.agentType` is the definition id and may be any id with a `Valid=True` definition. Existing AgentInstance resources need no migration when upgrading.

This guide explains the purpose and scope of fleet administration settings. The
[API reference](../index.md) remains authoritative for exact fields,
request bodies, response schemas, status codes, and access requirements.

Administrators can create and manage definitions with `POST /api/agent-definitions`,
`GET`/`PUT`/`DELETE /api/agent-definitions/{id}`, and validate drafts with
`POST /api/agent-definitions/validate`. These routes expose the full declarative
definition, including setup and file templates, so they require administrator
access. An SVG icon is limited to 16 KiB and must use the supported shape and
presentation attributes; scripts, styles, event handlers, references, entities,
and unknown SVG content are rejected. A definition used by an AgentInstance
cannot be deleted; the API returns `409` with the referencing agents. Deleting
a definition that was modified concurrently also returns `409` with a message
to retry the request.

The administration read and catalog responses include `origin` (`built-in` or
`custom`), `edited`, `versionPinned`, and `newerBuiltInAvailable` status fields.
Writes and resets refresh these fields before responding. Direct changes to an
AgentDefinition resource are reflected after the definition controller
reconciles it.

`GET /api/agent-image-overrides` lists overrides by definition ID. Admins can
set one with `PUT /api/agent-image-overrides/{definitionID}` and remove it
with `DELETE` on that path. The PUT body contains a digest-pinned `reference`
and optional `credentialId`, `cliVersion`, and `buildId`. Only definitions
using `install.npm` accept overrides, and a credential must be a registry
credential the admin may use. Settings are stored separately from the
definition, so writes preserve other per-definition settings. Set and remove
operations are audit logged. Builds selected on the Images page populate the
CLI version and build ID metadata.
Validation returns `valid`, field-path `errors`, and `warnings`; create and
update return the same structured diagnostics with status `400` when validation
fails. Validation also performs CPU-only Helm chart render checks for both
persistent and task workloads. Render failures use the `render.persistent` or
`render.task` path, and invalid drafts are rejected before create or update
writes them. Template references to missing map keys are reported as render
errors.

`/api/agent-resource-defaults` reads and updates fleet resource values keyed by
agent definition ID, including custom definitions. Each of the four CPU and
memory request and limit fields falls back independently when sent as an empty
string. These values are stored outside the AgentDefinition and combined with
the definition's `spec.resources` when an agent is rendered. The GET response
includes both effective values and saved fleet overrides; a deleted definition
with saved resources is returned with `orphan: true`, and an entry can be
removed with `remove: true`.

`/api/agent-defaults` continues to manage the legacy image defaults. For npm
based definitions, the image repository and tag refer to `install.baseImage`,
while the npm package and version remain intact. Use `/api/agent-definitions`
for definition metadata and validation. On startup, resource-only edits to a
built-in definition migrate into the shared settings; definitions with other
edits are left untouched for an administrator to migrate manually. Existing
agents keep their saved resource values.

## Pull credentials

Image settings and `AgentDefinition.spec.install` accept an optional
`pullCredential` ID. Admins can list eligible registry credentials with
`GET /api/credentials?pullCandidates=true`; the list excludes credentials
owned by regular users. The same query returns `403` to regular users. A
credential referenced by a setting or AgentDefinition cannot be deleted; the
conflict response identifies its uses in `usedBySettings`. Regular users
cannot set a pull credential on an agent definition or per-agent image
settings; invalid or unauthorized references return `400`.

`GET /api/credentials?attachable=true` returns credentials the caller can
attach to an agent. Admins see their own, shared, and unowned credentials;
regular users see the same credentials as the regular list. This option
cannot be combined with `pullCandidates=true` (the API returns `400`). Without
`attachable=true`, admins continue to receive the full credential list for
the Credentials page.

## Instance defaults

Agent defaults set the image and resources new instances use. An instance
that has no image of its own follows its agent definition's image, so a
changed default reaches it on its next **Update**; an image set on the
instance is kept.

`GET /api/settings/npm-registry` and `PUT /api/settings/npm-registry`
(`{"registry": "https://..."}`, admin only) set the npm registry the
`agent-cli-install` init container uses to install Claude Code, Codex and pi
from their pinned npm packages, for example an internal mirror. `""` means
npm's default registry. Agents use it the next time they install their CLI.

`GET /api/settings/node-scheduling` (user) and `PUT /api/settings/node-scheduling`
(`{"allowNodeScheduling": true}`, admin) control whether agents can set
node selectors and tolerations on their pods. When `allowNodeScheduling`
is `true`, users can configure `nodeSelector` and `tolerations` per agent
to control which cluster nodes their pods schedule on. When `false` (the
default), the API rejects non-empty values and clears existing values on
any edit or update. Runtime classes describe available cluster execution
environments; the user field gating settings control which optional instance
fields non-admin callers may set.

`GET /api/settings/custom-pod-labels` (user) and
`PUT /api/settings/custom-pod-labels` (`{"allowCustomPodLabels": true}`,
admin) control custom labels on agent pods. The setting is off by default.
While off, the API rejects non-empty `labels` values and omits stored labels
from renders; it does not change running agents. Labeled agents show **Update
available** until the next **Update** removes the labels from the pod template.

## Toolbox catalog

`GET /api/settings/harness-tool-images` returns the toolbox catalog and an
`ETag` header. Send the ETag as `If-Match` in a subsequent `PUT` to prevent
overwriting a change made by another admin; the server returns `412` when
the catalog changed since you last read it. Omitting `If-Match` means no
precondition (the PUT succeeds regardless). Each entry's
`tools` field is an array of command names shown as **Tools provided** on the
Harness page. A missing or empty list means AgentHive skips capability
command checks for that image. The catalog may be empty; otherwise exactly
one entry must have `isDefault: true`. Each entry has a stable `id`; send it
back when editing or renaming the entry. Older clients may omit IDs and are
matched by name. New entries should omit the ID so AgentHive can assign one.

An agent response includes `spec.followedToolboxImageId` when it follows a
catalog entry. An absent or empty value means the rendered `toolsImageRepository`
and `toolsImageTag` are pinned. Create requests follow a named catalog entry
through `capabilities.toolbox.image`, or follow the current default when the
toolbox is enabled and no explicit image fields are sent. Explicit
`toolsImageRepository` and `toolsImageTag` remain pinned. Update requests keep
the current mode when image fields are omitted or equal to the stored values;
send `pinToolsImage: true` to pin the current version. Selecting a catalog
image through `capabilities.toolbox.image` switches the agent to following it.
Removing an entry with followers returns `409` and reports the visible agents.

`POST /api/instances/move-toolbox-image` moves selected agents to a named
catalog image. It requires an administrator session or a full-scope API key;
read-only API keys are refused. For example:

```json
{
  "ids": ["agent-id-1", "agent-id-2"],
  "image": "Developer",
  "restart": false
}
```

`ids` must contain at least one agent ID. The target `image` is resolved once
from the catalog; an unknown name returns `400` without changing agents. The
server rereads each agent immediately before updating it and continues after
individual failures. Task-mode, provisioning, deleting, toolbox-disabled,
restored-but-not-deployed and already-matching agents are returned as skipped.
Unknown IDs and failed updates are returned as errors in the per-agent
`results` array. A successful move re-renders the agent, so waiting chart and
settings changes also apply. With `restart: true`, an active agent task is
cancelled before restart. Stopped agents are moved and remain stopped. If the
move succeeds but restart fails, that result has `updated: true` and includes
the restart error.

The operation returns `updated`, `skipped` and `errors` totals and one result
per ID. A result includes `id`, `name`, `updated`, optional `skipped`,
`reason` or `error`, and `restarted` when the restart succeeds.

## API key expiry settings

`GET /api/settings/api-key-expiry` returns the configured default and maximum
expiry in days. Any signed-in user can call it, including with a read-only API
key, so the **Create API key** dialog can show the current limits. `PUT /api/settings/api-key-expiry` updates both values and requires administrator
access; a read-only API key cannot call it. Without an explicit setting, the
default is 30 days and the maximum is 90 days. See the [API reference](../index.md)
for the request and response schemas.

## Image recipes and build target

Administrators manage image build recipes with `GET`/`POST /api/images/recipes`,
`GET`/`PUT`/`DELETE /api/images/recipes/{name}`, and
`POST /api/images/recipes/{name}/reset`. A recipe contains its Dockerfile,
repository name, and base toolbox selection. New recipes can start from a
built-in seed, copy an existing recipe, or provide those fields directly.
Reset restores a built-in recipe to its seeded contents.

`GET` and `PUT /api/settings/image-build-target` configure the destination
registry prefix and the ID of an existing admin-owned registry credential.
`POST /api/settings/image-build-target/check` checks registry access and
reports whether push access was granted; credential values are never returned.
`POST /api/images/recipes/{name}/build` starts a build and accepts an optional
tag. The API returns `202` with a `Pending` build record; a recipe can have
only one pending or running build at a time. `GET /api/images/builds` lists the
newest records first, and `GET /api/images/builds/{id}` refreshes the record
from Kubernetes before returning it. Successful records include an image
reference with its digest. Build history retains the newest 50 records.

`GET /api/images/builds/{id}/logs` streams the build pod's output while its
Kubernetes Job exists. Set `?follow=false` for a snapshot. Kubernetes removes
finished Jobs after their retention period, and their logs expire with them.
`POST /api/images/builds/{id}/cancel` deletes a pending or running Job and
records who cancelled it; finished builds return `409`.

All these routes require administrator access, including for API keys.
See the [API reference](../index.md) for request and response schemas.

## Exposure and storage

The domain setting supplies defaults for generated hostnames. Routing settings
select Ingress or Gateway API exposure and shared route metadata. These values
affect newly rendered resources when an instance is created or updated. The
storage class setting selects the default class for new claims; existing volume
claims retain their class.

`GET /api/storage-defaults` returns the effective config, data, workspace and
temporary workspace sizes, plus the temporary home folder size, and is
available to users. Administrators can set these values with
`PUT /api/storage-defaults`; any supplied size must be a positive Kubernetes
quantity. The built-in defaults are 10Gi for config, 40Gi for data, 40Gi for
workspace, 10Gi for temporary workspace and 10Gi for the home folder. An
omitted `storageHomeSize` on PUT keeps its saved value; `""` resets it to
10Gi. An explicit size supplied when creating an agent takes precedence over
its corresponding default. A size cannot be changed through
`PUT /api/instances/{id}`: a changed config, data, or workspace size returns
HTTP 400. `storageHomeSize` can be changed in an instance update and takes
effect on restart; an empty string follows the fleet default. See
[Persistent volumes and deletion](../../reference/storage.md#persistent-volumes-and-deletion)
for how the namespace storage quota is calculated, and
[Temporary home folder](../../reference/storage.md#home-folder) for
the home limit's lifecycle.

## Capabilities and harness

The capability catalog describes available extensions and their configurable
fields. Capability fleet settings provide shared values consumed by capability
definitions. Buildkit isolation is separately exposed as a user-readable
projection for the create and edit flow; the full fleet settings remain
administrative.

Harness settings control the default tool images, runtime image, capability
images, resource defaults, labels, and built-in skills used while rendering
instance workloads. Changes that affect an already-created instance are
reported as update availability and take effect when that instance is updated.

Capability fleet settings are available at
`/api/capabilities/{id}/fleet-settings`. A successful GET or PUT response
includes `overridden`, the dotted paths that have stored administrator values.
To restore defaults, send `null` for a known setting; a group reset removes all
its stored sub-keys:

```json
{"values":{"image":null}}
```

For a single override, address its dotted path inside the group, such as
`{"values":{"image":{"tag":null}}}`. Unknown keys remain invalid, including
keys whose value is `null`.

## Network policy and internal TLS

Administrators can read or replace the live agent ingress policy with
`GET` and `PUT /api/settings/network-policy`. The request replaces both
`mode` (`open`, `restricted`, or `restricted-cilium`) and `ingressFrom`, a
list of Kubernetes NetworkPolicy peers. The response includes `effectiveMode`,
`ciliumAvailable`, and `authModeIgnoresRestriction`; a successful `PUT` also
returns `applied.namespaces` and per-namespace `applied.failed` details.
Validation errors, including invalid peers or selecting `restricted-cilium`
without the CiliumNetworkPolicy CRD, return `400`. The save synchronously
reconciles managed namespaces; under `auth.mode: none`, restricted settings
are retained but the effective mode is open.
The response also includes `egressProxy.installed`, `desiredPods`, and
`readyPods`, read from the optional proxy Deployment. Installing the proxy
does not by itself change agent egress.

`egressProxyMode` sets which agents use the installed egress proxy: `off` none,
`optional` those whose owner turns it on, `default` all unless the owner turns
it off, and `required` all. Leave the field out to keep the current mode. A mode
other than `off` returns `422` while the proxy isn't installed. Running agents
switch at their next restart. The response's `egressProxyAgents` has the counts
`using` and `total`, and in `pending` the agents that switch at their next
restart. Deleted agents and finished task agents aren't counted.
`PUT /api/settings/network` and the preview accept the same field.

`GET /api/settings/internal-tls-status` reports the in-cluster HTTPS
certificate source, readiness, transition phase, CA fingerprints and
transition timestamps. It never returns certificate or private-key data.
`POST /api/settings/internal-tls/rotate` starts a built-in CA rotation and
returns `202` with the updated status. For example:

```sh
curl -X POST -b "$COOKIE" "$AGENTHIVE_URL/api/settings/internal-tls/rotate"
```

The route requires admin access and a writable API key when using API-key
authentication. It returns `409` with reason `switch_in_progress` if another
CA switch is active, or `cert_manager` when cert-manager manages the
certificate. In the latter case, cert-manager continues to renew it. The
normal trust overlap and retirement periods apply to a requested rotation.

`POST /api/settings/internal-tls/retire` retires the old CA immediately after
a rotation's serving certificate has switched (phase `retiring`). It removes
the old CA from every agent's trust bundle. Returns `409` with reason
`not_retiring` if the phase is not `retiring`, or `cert_manager` when
cert-manager manages the certificate. For example:

```sh
curl -X POST -b "$COOKIE" "$AGENTHIVE_URL/api/settings/internal-tls/retire"
```

All three endpoints require admin access; API keys must be writable admin keys.
See the [API reference](../index.md) for complete schemas and responses.

### Agent egress

`GET /api/settings/agent-egress` returns the fleet-wide agent egress settings:
`agentEgress` (`open` or `restricted`), `cilium` (whether Cilium is detected),
`defaultBuildEgressPresets` (preset names for build namespaces), and
`ownersMayChangeBuildEgress` (whether owners can override build egress),
`egressProxyMode` (`off`, `optional`, `default`, or `required`),
`egressProxyInstalled`, and `egressProxyRunning` when the proxy Deployment can
be read. This endpoint is available to all signed-in users.

`POST /api/egress-proxy/check` checks a model URL before an agent is created.
Send `url`, the currently selected `egressPresets`, and optionally the agent's
own `noProxy` entries. The response's `result`
is `ok` when the proxy can reach the host, `refused` when it cannot,
`opened` when a required or selected preset permits a direct connection, and
`unknown` when DNS could not be checked. A refused response lists selectable
presets that would permit the connection. `needsNoProxy` indicates that the
host is not covered by the complete bypass list, including the supplied names
and active presets. The endpoint limits concurrent lookups and returns `429`
when busy. It never returns resolved IP addresses.

The agent egress switch is also part of the network policy settings.
`PUT /api/settings/network-policy` accepts `agentEgress` alongside `mode`
and `ingressFrom`. Setting `agentEgress` to `restricted` applies a
default-deny egress policy to every agent, with capability requirements
and presets as the only allowed destinations. See the
[egress preset reference](../../reference/egress-preset.md) for how
presets work, and [Network isolation](../../admin/network.md) for
the admin-facing Network page.

## Egress presets

Egress presets are reusable lists of egress rules. Only administrators can
create, update, and delete them. All signed-in users can read the catalog
to choose presets for their agents. See the
[egress preset reference](../../reference/egress-preset.md) for the
Kubernetes CRD fields and `kubectl` examples.

**List presets:** `GET /api/egress-presets` returns an array of
`EgressPreset` objects in their Kubernetes shape: `metadata.name`, `spec`
(`displayName`, `description`, `attach` (`required`, `default` or
`optional`), the `egress` rules, optional, Cilium-only `hosts`, and optional
`noProxy` entries, which bypass the proxy for up to 32 host names or IP
addresses), and `status.conditions`. Each preset also carries
`opensInternetDirectly`, which says whether it permits direct access to all
public addresses on any port, and the usage fields `usedBy`,
`usedByBuildEgress`, `usedByChildrenLists` and `usedBySettings` (lists, left
out when empty). Read-only API keys may list presets.

**Create a preset:** `POST /api/egress-presets` (admin only). The request
body is an `EgressPreset` object: `metadata.name` and `spec`. Returns `201` with an
`EgressPresetResponse` containing the created preset and any validation
`warnings`. Returns `409` if the name already exists, `422` for invalid
rules (such as host names without Cilium), `503` with host names while
AgentHive hasn't yet found out whether Cilium is installed, and `400` for
malformed input.

```sh
curl -sS -X POST "$AH/api/egress-presets" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{
    "metadata": { "name": "internal-git" },
    "spec": {
      "displayName": "Internal Git server",
      "description": "Git server in the dev namespace on TCP 443.",
      "attach": "optional",
      "egress": [
        {
          "to": [
            {
              "namespaceSelector": {
                "matchLabels": { "kubernetes.io/metadata.name": "dev" }
              },
              "podSelector": { "matchLabels": { "app": "gitlab" } }
            }
          ],
          "ports": [{ "port": 443, "protocol": "TCP" }]
        }
      ]
    }
  }'
```

**Get a preset:** `GET /api/egress-presets/{name}` returns the preset.
Returns `404` if not found.

**Update a preset:** `PUT /api/egress-presets/{name}` (admin only).
Returns `200` with the updated preset and warnings. Changes apply live
to affected agents without a restart. Returns `404` if not found, `422`
for invalid rules.

**Preview a preset change:** `POST /api/egress-presets/{name}/preview`
(admin only) shows which agents would be affected. The request body can
be a full `EgressPreset` or just `{"attach": "required"}` to preview
only an attach-mode change. The response is an `EgressPresetPreview`
with `affectedAgents` (each with `agent`, `policiesAdded`,
`policiesRemoved`) and `warnings`. Returns `503` when the network policy
controller is not ready.

**Delete a preset:** `DELETE /api/egress-presets/{name}` (admin only).
Returns `204` on success. Returns `409` if the preset is in use, with
the response listing `agents`, `buildEgress`, `childrenLists`, and
`fleetDefault` references. Returns `404` if not found.

**Reset a built-in preset:** `POST /api/egress-presets/{name}/reset`
(admin only) restores a built-in preset to its original contents.
Returns `200` with the reset preset, or `404` for non-built-in presets.

### Instance network diagrams

`GET /api/instances/{id}/network` returns the effective network policy details
for an instance. Its `diagrams` object contains `agent`, and `sandbox` and
`build` when those namespaces exist. Each diagram has `in` and `out` lines.
A line's `state` is `allowed`, `partly`, `blocked`, `problem`, or
`ownerCanAdd`; `reason` is a fixed code, while `places`, `presets`, `rules`,
and `canAdd` identify the policy details behind the state. These states
summarize the policies AgentHive applies. They do not test live connectivity.
CIDR places include an `except` list when the policy excludes narrower address
ranges from the displayed range.
Selector places expose `namespace`, `namespaceLabels`, and `podLabels` as
separate fields; label expressions are readable strings such as `app=web`.

`POST /api/instances/{id}/network/preview` accepts `egressPresets`, and
optionally `egressProxy` and `noProxy`, then returns the diagrams and effective
proxy state for those values without changing policies. The owner must supply
the full proposed preset list. Unknown, duplicate, or invalid preset names
return `400`.

`PUT /api/settings/network` saves ingress mode and peers, egress mode, and
preset attach modes together. The server validates all fields before writing.
The response's `parts` has `network` and one `attach:<preset-name>` for each
preset, with the status `saved`, `failed` (with `error`) or `notAttempted`;
later parts are not attempted after a failure. `appliedFailures` lists the
namespaces where the saved rules couldn't be applied yet. Attach modes are written first, then network settings, which
reconcile existing agents once.

### Network policy preview

`POST /api/settings/network-policy/preview` (admin only) shows which
agents would change if the network policy settings were applied. The
request body is a `SetNetworkPolicySettings` object (`mode`,
`ingressFrom`, and optionally `agentEgress`). The response is a
`NetworkPolicyPreview` with `changedAgents` (agents whose policies would
change), `defaultPresetsAdded` (preset names attached to existing agents
when switching to restricted egress), `warnings` (agents likely to lose
access they use today), and `diagram` / `savedDiagram` for the proposed and
currently saved settings. The request also accepts `restricted-cilium` when
Cilium is available, and an optional `attach` map of preset names to attach
modes. It also accepts `egressProxyMode` and reports `egressProxyChanges`:
agents switching on or off at their next restart, presets ignored under
Required, and model URLs that the proxy refuses without a matching preset.
The response's `egressProxyAgents` includes the applied proxy count and agents
pending a restart.
`noInternet` lists agents that will lose internet access when the change turns
off their proxy while restricted egress applies and no effective preset opens
the internet. `modelUnreachable` also includes agents whose matching preset
opens the host but whose `noProxy` list does not bypass the proxy. Credentials
are removed from model URLs in that list. Returns
`503` when the controller is not ready.

## Credentials and ownership

### Child agent limits

The **AgentHive access** capability has fleet settings under its capability
settings: `defaultMaxChildren` (default 3), `maxChildrenLimit` (default
10), `finishedChildTTL` (default 24h), and `apiURL` (empty selects the
in-cluster HTTPS URL). The parent's per-instance `maxChildren` cannot exceed
the fleet maximum. Finished task children are deleted after the configured
TTL; persistent children remain until deleted directly or with their
parent. Changing the fleet settings affects child creation and cleanup
behavior; it does not change existing parents' configured child limit.

Credential values are write-only. The API returns credential metadata, never
stored secret values. Every credential kind accepts an optional `description`
of up to 500 characters; an empty string in an update clears it. Owner
administration and rekeying are sensitive actions;
use the operation-specific authorization requirements in the reference and
start owner rekeying with its dry-run mode.

The credential library also supports the `file` kind for small configuration
files. A file credential has a `fileName`, content supplied as base64 on
create or when replacing it, and optional `envVar` metadata.
Decoded content is limited to 64 KiB and is never returned by the API.
Omitting content during an update keeps the existing file. The returned
metadata includes its size and file name. File credentials follow the same
ownership and sharing rules as other credentials; they cannot be deleted
while attached to an agent.

## Task handoff size

`GET /api/settings/task-handoff` returns the fleet's `maxBytes` limit for a
handoff file. The default is 8192 bytes (8 KiB); administrators can set it to
8192 or 16384 (16 KiB) with `PUT /api/settings/task-handoff`, for example:

```json
{"maxBytes": 16384}
```

Other values return `400 Bad Request`. The setting applies to task and
task-mode runs that start after the change; an active run keeps the limit
recorded when it started. See the [task handoff contract](tasks.md#task-handoffs)
for the file format and request options.

## Agent metrics status

`GET /api/metrics/status` reports whether metrics are enabled, the source, availability, reason, interval and retention. `available` is omitted until the first collection attempt completes; `collecting` is true during that initial attempt. Admin responses also include `lastCollection`, `lastCleanup` and `storage`; those fleet-wide fields are omitted for other signed-in users. With metrics disabled, only `enabled` and `source` are meaningful. Read-only API keys may call this route. See [Agent metrics](working-with-agents.md#agent-metrics) for per-agent history.

## Conversations with agents

The owner of a persistent agent with the Chat capability can write to it. Each
message starts a run in the conversation's own session, and the run's handoff
is the reply. Start a conversation with `POST /api/chat/conversations`:

```json
{"agentId": "abc123def456", "text": "Review the open changes and report what needs attention."}
```

Then read `GET /api/chat/conversations/{id}` until its `state` is no longer
`waiting` or `working`:

| `state` | Meaning |
|---|---|
| `waiting` | A message or an answer waits for the agent. |
| `working` | The agent works on it. |
| `asking` | The agent asked something. Answer it with `POST /api/chat/questions/{id}/answer`. |
| `done` | The newest entry in `items` is the reply. |
| `failed`, `rejected` | The newest entry says why in `detail`. `POST /api/chat/messages/{id}/resend` tries again when `canResend` is true. |

| Route | Purpose |
|---|---|
| `GET /api/chat/threads` | List conversations, questions and notes. `waiting` has the ones with an open question. |
| `POST /api/chat/conversations/{id}/messages` | Send the next message. |
| `DELETE /api/chat/messages/{id}` | Take back a message that still waits. |
| `GET /api/chat/runs/{id}/output` | Read a run's output, also while it runs. |
| `POST /api/chat/runs/{id}/stop` | Stop a run. |
| `DELETE /api/chat/conversations/{id}` | Delete a conversation that has no active run. |
| `GET`, `PUT /api/settings/chat` | Read or change the limits (admin). Fields missing in a `PUT` stay as they are. |

A message to a stopped agent returns `409`, one over a limit `429`. Admins can
read other users' conversations but not write in them. Read-only API keys can
use the `GET` routes except the run output; agent API keys can't use any.

## Telegram channels

An administrator configures one Telegram bot for the install. The token is write-only: `PUT` accepts it, while `GET` returns only whether it is configured, its public username, and connection state. `DELETE` removes the token.

Signed-in users can list their linked channels, request a one-use link code, and unlink Telegram. Link codes expire after 10 minutes. `GET /api/chat/channels` is allowed for read-only API keys; link creation and unlinking require a normal user session. Agent API keys cannot use these routes. Users without an authenticated subject, including `auth.mode: none`, receive `400`.

| Method and path | Purpose |
|---|---|
| `GET /api/settings/chat/telegram` | Read `configured`, `botUsername`, `state` and a safe `error` message. The token is never returned. |
| `PUT /api/settings/chat/telegram` | Store the bot token in a Kubernetes Secret. |
| `DELETE /api/settings/chat/telegram` | Remove the bot token. |
| `GET /api/chat/channels` | List the caller's channel links and their blocked state. |
| `POST /api/chat/channels/telegram/link` | Create a 10-minute code and Telegram deep link. |
| `DELETE /api/chat/channels/telegram` | Unlink the caller's Telegram account. |

A linked account can answer only questions owned by that AgentHive user. A reply to a bot question selects it directly. Without a reply, one open question is selected automatically; if several are open, the bot returns buttons for the caller to choose. The first answer counts.
