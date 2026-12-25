# Agentic upgrade: AgentHive on Kubernetes

## Optional agent metrics

Metrics collection is opt-in. To enable it during an upgrade, add `metrics.enabled: true` to the values file and confirm the chart can create the metrics PVC. metrics-server must be installed and reachable. The volume defaults to 10Gi and seven days of history; turning metrics off removes that PVC and its history. See [agent metrics installation](docs/admin/install.md#optional-agent-metrics).

This file is written for an AI coding agent (Claude Code, Codex, opencode,
...). A user hands it to you with something like *"Upgrade AgentHive on my
cluster, follow agentic-upgrade.md"*. Follow the steps in order. Only the
user can answer the questions in step 4, so ask them. Don't guess.

What you are upgrading: an existing Helm release of the `agenthive` chart
(published as `oci://ghcr.io/vadimzharov/charts/agenthive`). Upgrading it
replaces AgentHive's own pod: the admin UI and REST API. Agent instances are
separate Helm releases in their own namespaces. The upgrade doesn't touch
them, and they keep running. Existing agents show **Update available** where
their render differs; use Update or Update all to apply the current chart and
settings, then Restart when the agent pod has pending changes. See
[Agent lifecycle](docs/concepts/agent-lifecycle.md) for the full flow. If there's no
existing install, follow [`agentic-install.md`](agentic-install.md) instead.

## Ground rules

- **Read-only until the user confirms.** Steps 1 to 5 only inspect the
  cluster and edit a local values file. Don't run `helm upgrade`, `kubectl
  patch`, or anything else that changes the cluster before the user says yes
  in step 6.
- **Never uninstall to upgrade.** `helm uninstall` deletes the
  `agenthive-saved-configs` PVC (saved agent logins and session histories)
  and AgentHive's settings, and orphans the running instances. Always upgrade
  in place, with the same release name and namespace.
- **Never handle secret values.** Don't ask for tokens, registry passwords or
  keys in chat, and never write them into the values file. If a new Kubernetes Secret is
  needed (e.g. image pull credentials), give the user the command to run
  themselves (in Claude Code they can prefix it with `!`), then check only
  that it exists, by name. Don't call
  `GET /api/instances/{name}/password`.
- **The values file is the source of truth.** Upgrade with `-f <values
  file>`, not `--reuse-values`. `--reuse-values` keeps every old override,
  including old image tags, and ignores the new chart's defaults.
- **Read every release you skip.** Upgrading from 0.1.0 to 0.4.0 means
  reading 0.2.0, 0.3.0 and 0.4.0, not just 0.4.0. On 0.x, minor versions can
  contain breaking changes.
- Use the user's current kubeconfig context unless they name another one.
  Pass `--kube-context`/`--context` explicitly if they do.
- **Crossing v0.4.0 needs a stop at v0.4.0.** Only v0.4.0 moves instance
  records from ConfigMaps to `AgentInstance` resources. Releases after it
  can't, and refuse to start (crash-loop, nothing changed) if they find a
  record that was never moved. If the installed version is below 0.4.0 and
  the target is above it, upgrade to v0.4.0 first, run step 8's checks
  (every instance listed by `kubectl -n "$NS" get agentinstances`), then
  upgrade to the target as a second upgrade. Plan both with the user in
  step 4.
- **Crossing v0.6.5 removes the flat capability REST aliases.** Clients
  must send `spec`/request `capabilities` maps, use
  `/api/capabilities/{id}/fleet-settings`, and send toolbox image notes as
  `description`. Old flat fields and named alias routes receive `400` or
  `404`. Direct CR writers must also switch to `spec.capabilities`. The
  CRD keeps schema-only flat properties in v0.6.5 so skipped-release
  upgrades preserve old values while startup migration copies them into the
  map; this is a temporary compatibility exception, not support for writing
  the old shape. Installations older than v0.6.0 must first upgrade to
  v0.6.0 or later and confirm the Kubernetes ConfigMap-to-AgentInstance migration has
  completed before continuing to v0.6.5. A later release will remove the
  compatibility schema after the writer transition is safe.
- **Crossing v0.7.0 needs v0.6.8 or later first** when any AgentInstances
  exist: back up the AgentInstances (`kubectl get agi -A -o yaml >
  agi-backup.yaml`) and let v0.6.8's capability migration write its marker
  before upgrading. The backup is a record only: never create or apply
  records from it (see Step 9). After the upgrade, every persistent agent needs an Update
  to migrate its volumes. The full procedure, including rollback limits, is
  [Upgrading to v0.7.0](#upgrading-to-v070) under Step 8.
- **Upgrading to v0.7.1:** if your values set
  `auth.networkPolicy.enabled: true` with `auth.mode: local` or `none`, remove
  the setting or set it to `false` before upgrading. The chart accepts this
  setting only with `auth.mode: proxy` and otherwise refuses to render.
- **Crossing v0.3.0 is a two-part job.** Instances created before v0.3.0
  stop being managed by AgentHive after the upgrade (they keep running, but
  disappear from the UI and API) until they're migrated with
  [`agentic-migrate-v0.3.md`](agentic-migrate-v0.3.md). If the installed
  version is below 0.3.0 and the target is 0.3.0 or newer, plan both parts
  with the user (step 4) and do the migration right after step 8.

## Step 1: Check prerequisites

Before upgrading, make an encrypted control-plane backup and verify it can be
opened. Follow [Back up and restore](docs/admin/backup-and-restore.md) for the
UI workflow, both recovery cases, and the information the archive does not
contain. Keep the Helm values file, referenced Kubernetes Secrets, and agent
volume backups separately.

Run these and report any failures before going further:

```sh
kubectl version
helm version                           # Helm 3.8+ (OCI charts)
kubectl config current-context
kubectl auth can-i update clusterroles          # must be "yes": the chart owns a ClusterRole
kubectl auth can-i update clusterrolebindings   # must be "yes"
kubectl auth can-i create customresourcedefinitions   # must be "yes": the chart installs/updates agentinstances.agenthive.io
kubectl auth can-i update customresourcedefinitions   # must be "yes"
```

After step 2, also check the AgentHive namespace:
`kubectl auth can-i patch deployments -n <namespace>` must be "yes".

Confirm the context with the user: *"I'm about to inspect and upgrade
AgentHive in context `<name>`. Is that the right cluster?"*

Optional tools that make step 3 better: `gh` (logged in, with access to
`vadimzharov/agenthive`) for release notes, and the `helm diff` plugin for
step 6. The upgrade works without them.

## OpenCode 2.x upgrade choice

AgentHive v0.10.0's built-in OpenCode image is 2.6.7. Before upgrading, decide
whether existing OpenCode agents should stay on 1.x. To keep them there, set
the OpenCode image on the Harness page to
`ghcr.io/anomalyco/opencode:1.19.6` before updating any agents. Otherwise, each
existing persistent agent moves when it is updated, edited and saved, started
from a stopped state, or re-rendered and then restarted. If a 1.x agent is
stopped before the change is applied, **Start**, **Edit** and **Update** keep
warning about the move until a 2.x agent container has actually started. Make
a full agent backup first: 2.x migrates session data in place,
and sessions created on 2.x are unavailable if the agent later returns to 1.x.
To go back, temporarily set the Harness OpenCode image to
`ghcr.io/anomalyco/opencode:1.19.6`, create a new agent from the 1.x full-agent
backup, set the restored agent's **Agent image** repository and tag to
`ghcr.io/anomalyco/opencode:1.19.6`, then immediately restore the Harness
default to 2.6.7. While the Harness default is 1.19.6, any other agent that
follows it and is re-rendered and restarted can move to 1.x. Schedule a quiet
window and avoid updating, saving edits to, or starting those agents until the
default is back at 2.6.7. Agents with their own image pin are unaffected. After
the default is restored, only the new agent stays on 1.19.6.

An admin-edited OpenCode definition keeps its command through an upgrade. If
it still uses `opencode web`, change it to `opencode serve` or reset the
opencode definition before moving its agents to 2.x. The `serve` command also
works on 1.x.

## Step 2: Discover the existing install (read-only)

```sh
# Find the release. Match the chart name "agenthive-<version>" exactly:
# agent instances show up too, as "agenthive-instance-<version>".
helm list -A | awk 'NR==1 || $(NF-1) ~ /^agenthive-[0-9]/'
```

If nothing matches, stop and suggest `agentic-install.md`. If more than one
matches, ask which one. Record **namespace**, **release name**, **chart
version** and **app version**.

```sh
NS=<namespace>; REL=<release>
helm get values "$REL" -n "$NS" -o yaml          # what the user set
helm history "$REL" -n "$NS" --max 5             # last revisions, for rollback
helm get metadata "$REL" -n "$NS"                # APPLY_METHOD (step 7); no such line = Helm 3, client-side
kubectl -n "$NS" get deploy,pods,pvc
kubectl -n "$NS" get deploy agenthive -o jsonpath='{.spec.template.spec.containers[0].image}{"\n"}{.spec.strategy.type}{"\n"}'
kubectl get nodes --no-headers | wc -l           # >1 matters for step 6
```

Check the running build and record what exists, so step 7 can compare:

```sh
kubectl -n "$NS" port-forward svc/agenthive 18080:80 &
curl -fsS http://127.0.0.1:18080/api/version
curl -fsS http://127.0.0.1:18080/api/instances    | jq -r '.[].spec.name' | sort > /tmp/agenthive-instances-before.txt
curl -fsS http://127.0.0.1:18080/api/saved-configs | jq -r '.[].name'     | sort > /tmp/agenthive-saved-configs-before.txt
curl -fsS http://127.0.0.1:18080/api/settings/harness-tool-images
curl -fsS http://127.0.0.1:18080/api/settings/harness-runtime-image   # 404 before the agent-runtime existed; that's fine
kill %1
```

(No `jq`? `python3 -c 'import json,sys; ...'` does the same.)

If the pod isn't Running or the PVC isn't Bound **before** the upgrade, stop
and report it. Don't upgrade a broken install.

Now find the user's **values file**. Ask: *"Do you have the values file this
was installed with (e.g. `agenthive-values.yaml`)? Where is it?"*

- If they have it, compare it with `helm get values` (ignore key order). If
  they differ, show the difference and ask which one is current.
- If they don't, offer to create `agenthive-values.yaml` from
  `helm get values "$REL" -n "$NS" -o yaml` (drop the `USER-SUPPLIED VALUES:`
  header).

Note anything unusual in the user-supplied values:

- **`image.repository` / `image.tag`** set: the install runs a custom or
  mirrored image, not the chart's release image. Upgrading the chart won't
  change the image unless you change these. Ask about it in step 4.
- **`instanceDefaults.toolsImage`** set: same idea. And see step 3, last
  two bullets. If it points at a private registry or mirror, the cluster
  probably can't pull from GHCR, which matters for the agent runtime too.

## Step 3: Pick the target version and find out what changed

List the published chart versions. The chart is public, so this works
without credentials:

```sh
TOKEN=$(curl -fsS "https://ghcr.io/token?scope=repository:vadimzharov/charts/agenthive:pull" | jq -r .token)
curl -fsS -H "Authorization: Bearer $TOKEN" https://ghcr.io/v2/vadimzharov/charts/agenthive/tags/list
# or: crane ls ghcr.io/vadimzharov/charts/agenthive
```

The default target is the **highest stable version** (no `-rc`/`-beta`
suffix). If the installed version is already the latest, tell the user and
stop, unless they asked for a specific version.

Make the list of every version **after** the installed one, up to and
including the target. Then, for each version in that list:

1. **Read its release notes** (tag `vX.Y.Z`):
   ```sh
   gh release view vX.Y.Z -R vadimzharov/agenthive --json body --jq .body
   ```
   If `gh` isn't available or has no access, ask the user to paste the notes
   from the project's GitHub Releases page. Don't skip this. Releases from
   v0.2.0 on start with up to two sections that matter here:
   - **⚠️ Upgrade notes**: breaking changes and the steps each change needs.
     Every item there must turn into either a values change (step 5), a
     question (step 4), or a post-upgrade action (step 8). Items that only
     say "None." need nothing.
   - **Chart values changes**: the `charts/agenthive/values.yaml` diff.

2. **Diff the chart's default values** against the previous version. This
   works even without release notes:
   ```sh
   helm show values oci://ghcr.io/vadimzharov/charts/agenthive --version <prev> > /tmp/ah-values-prev.yaml
   helm show values oci://ghcr.io/vadimzharov/charts/agenthive --version <this> > /tmp/ah-values-this.yaml
   diff -u /tmp/ah-values-prev.yaml /tmp/ah-values-this.yaml
   ```

Then cross-check against the user's values file:

- **Keys the user sets that were renamed or removed.** These must change, or
  the setting is silently ignored. Propose the new key.
- **Keys the user sets whose default changed.** Their value still wins; mention
  it only if the release notes say the old value is now wrong.
- **New keys** that need a decision (not just a sensible default). Ask about
  them.
- **Image overrides** (`image.*`): with a pinned tag the upgrade changes the
  chart but not the app. Usually the right answer is to remove the override
  so the chart's release image is used. Ask.
- **Agent-tools image.** `instanceDefaults.toolsImage` only seeds the Harness
  catalog while that catalog is empty, so a newer default in the chart does
  **not** reach an existing install. Compare the target chart's
  `instanceDefaults.toolsImage.tag` with the catalog you printed in step 2.
  If the chart ships a newer one, plan to add it on the **Harness** page
  after the upgrade (step 8). It's a UI change, not a values change.
- **Agent-runtime image.** Check whether the target chart has it:
  `helm show values oci://ghcr.io/vadimzharov/charts/agenthive --version <target> | grep -A2 runtimeImage`.
  If it does and the installed version didn't (step 2's
  `harness-runtime-image` call returned 404), this upgrade introduces it:
  every agent pod then mounts the agent-runtime image, and creating or
  editing **any** instance fails with a `400` until a runtime image with a
  tag is configured. With chart defaults that's automatic (the chart pins
  the GHCR release). Two cases need action:
  - The install mirrors images or uses its own registry (see step 2): the
    user must mirror `ghcr.io/vadimzharov/agenthive-agent-runtime:<tag>`
    (the tag from `helm show values`) or build `agents/agent-runtime`, and
    you set `instanceDefaults.runtimeImage` in the values file.
  - The target chart's `runtimeImage.tag` is empty (a dev build): ask for
    the runtime image to use.

  Unlike `toolsImage`, `instanceDefaults.runtimeImage` is read on every
  start, so a newer chart default reaches an existing install by itself,
  unless a runtime image was saved on the Harness page (step 2's
  `harness-runtime-image` output differs from the installed chart's
  default). Mention such an override: it pins the runtime until it's
  cleared or updated.

## Step 4: Ask the user

Ask everything in one message, numbered, with a suggested answer for each.
Only ask what step 3 actually raised. A typical message:

1. **Target version.** *"Upgrade from 0.1.0 to 0.3.0 (latest stable)?"* List
   the versions in between.
2. **Each upgrade note or values change that needs a decision.** Quote the
   note, say what you propose to change in their values file, and why.
3. **Image overrides**, if any: *"Your install pins `image.tag: sha-1234` from
   `registry.example.com`. Remove the override and use the release image
   (recommended), or keep your own image and give me the new tag?"*
4. **Drift**, if step 2 found any: which values to keep.
5. **Agent-tools image**, if the target ships a newer one: *"Add
   `agenthive-agent-tools:vX.Y.Z` on the Harness page and make it the
   default after the upgrade? New instances will use it; existing ones keep
   theirs until edited."*
6. **Agent runtime**, only if step 3 found this upgrade introduces it:
   *"After the upgrade every agent pod also mounts the agent-runtime image
   (`<image>:<tag>`). Your N existing agents keep running unchanged. Each
   one moves to the new layout the next time it's updated and restarted.
    Restarting ends that agent's live terminal session, so I won't do it
    for you. Leave them to move over on their next update (recommended), or
    tell me which ones to update and restart now?"* For a mirrored install,
   also ask for the mirrored runtime image (step 3).
7. **Only if the installed version is below 0.3.0 and the target is 0.3.0
   or newer:** *"After the upgrade your N existing agents (list them) stop
   being manageable until they're migrated to their new namespaces. Each
   migration stops that agent for a few minutes (longer for big
   workspaces) while its volumes are copied; logins, history and files
   are kept, hostnames too, passwords are regenerated. Migrate all of them
   right after the upgrade, one at a time?"* See
   [`agentic-migrate-v0.3.md`](agentic-migrate-v0.3.md) for what it does.
8. **Only if the target version is 0.1.0 and the cluster has more than one
   node** (issue #50, fixed in every later version): *"Upgrading to 0.1.0 can
   hang on multi-node clusters (the new pod can't attach the saved-configs
   volume while the old pod still has it). I can switch the Kubernetes Deployment to
   the `Recreate` strategy first: a short UI outage instead of a possible
   hang. OK?"* For any later target, skip this: the new chart already
   stops the old pod first, starting with the upgrade that installs it.
9. **Only if the installed version is below 0.4.0 and the target is above
   it:** *"Your instance records still have to move to the new
   `AgentInstance` format, and only v0.4.0 can do that; newer versions
   refuse to start until it's done. I'll upgrade to v0.4.0 first, check
   every agent is still listed, then upgrade to <target> as a second step.
   OK?"* Combine with item 7 when crossing v0.3.0 too: v0.3.x and its
   migrations come first.

## Step 5: Update the values file

1. Back it up: `cp agenthive-values.yaml agenthive-values.yaml.bak-$(date +%Y%m%d)`.
2. Apply only the agreed changes. Keep the file minimal: only keys that
   differ from the target chart's defaults. Don't copy the whole default
   values file in.
3. Validate against the **target** chart:
   ```sh
   helm template "$REL" oci://ghcr.io/vadimzharov/charts/agenthive --version <target> \
     -n "$NS" -f agenthive-values.yaml > /dev/null
   ```
   The chart's own checks fail the render, with a clear message, on invalid
   combinations (both Ingress and HTTPRoute enabled, HTTPRoute without
   `parentRefs`, ...). Fix the values file; don't work around them.

## Step 6: Confirm

Show the user:

- the values-file diff (`diff -u agenthive-values.yaml.bak-* agenthive-values.yaml`);
- if the `helm diff` plugin is installed, the rendered change:
  `helm diff upgrade "$REL" oci://ghcr.io/vadimzharov/charts/agenthive --version <target> -n "$NS" -f agenthive-values.yaml`;
- the exact commands you'll run (step 7);
- the impact: AgentHive's UI and API restart (seconds to a minute). Agent
  instances keep running. After the upgrade, existing agents show *Update
  available*. Nothing changes on them until someone clicks **Update** (per
  agent) or **Update all**. Update re-renders the agent's release; the agent
  pod then shows *Restart pending* and picks up the change on Restart.
  An edit+Save also applies pending updates.
- the rollback command (step 9).

Wait for an explicit yes.

## Step 7: Upgrade

If the user agreed to it in step 4 (question 8, target 0.1.0 only):

```sh
kubectl -n "$NS" patch deploy agenthive --type merge \
  -p '{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}'
```

Then:

```sh
helm upgrade "$REL" oci://ghcr.io/vadimzharov/charts/agenthive \
  --version <target> -n "$NS" -f agenthive-values.yaml --wait --timeout 5m
```

**Add `--force-conflicts`** when both are true: step 2 showed the Kubernetes Deployment
strategy as `Recreate` (someone applied the old #50 workaround with `kubectl
patch`), and `APPLY_METHOD` is `server-side apply`. Without it, Helm 4 fails
with `conflict with "kubectl-patch" … .spec.strategy.type`. Mention this in
step 6. It's only needed once; the chart owns the field afterwards.

A `Multi-Attach error` event for a few seconds while the old pod shuts
down is normal on multi-node clusters. If the upgrade instead times out
with the new pod stuck in `ContainerCreating` and that event repeating
(`kubectl -n "$NS" get events`), the target is 0.1.0 and you hit issue #50.
Tell the user, and with their OK apply the patch above. The rollout then
finishes. Don't uninstall or delete the PVC.

## Step 8: Verify and follow up

Don't report success until all of these pass:

```sh
kubectl -n "$NS" rollout status deploy/agenthive
kubectl -n "$NS" get pvc agenthive-saved-configs          # Bound
kubectl -n "$NS" port-forward svc/agenthive 18080:80 &
curl -fsS http://127.0.0.1:18080/healthz                   # ok
curl -fsS http://127.0.0.1:18080/api/version               # "v<target>", or the custom tag the user chose
curl -fsS http://127.0.0.1:18080/api/instances    | jq -r '.[].spec.name' | sort | diff /tmp/agenthive-instances-before.txt -
curl -fsS http://127.0.0.1:18080/api/saved-configs | jq -r '.[].name'     | sort | diff /tmp/agenthive-saved-configs-before.txt -
curl -fsS http://127.0.0.1:18080/api/settings/harness-runtime-image   # versions with the agent runtime: "tag" must not be empty
kill %1
# Versions with the AgentInstance CRD: one per instance, each with a PHASE
# (versions before the controller's status show it empty), and the
# controller holding its lease.
kubectl -n "$NS" get agentinstances
kubectl -n "$NS" logs deploy/agenthive | grep -E 'migrat|acquired lease|ERROR'
```

### Upgrading to v0.7.0

If AgentInstances exist, the installation must have run v0.6.8 or later
before this upgrade. Back up the AgentInstances before the v0.6.8
capability migration (`kubectl get agi -A -o yaml > agi-backup.yaml`, a
record only: see Step 9) and let that release finish its sweep. The marker is the `agenthive-capability-migration`
Kubernetes ConfigMap with `capabilities-map: v1`. If the chart reports
`AgentInstances exist without the capability migration marker`, roll back
to the previous version, upgrade through v0.6.8 or later, wait for its
migration marker, then retry v0.7.0. Fresh installs and installs without
AgentInstances are exempt; v0.7.0 writes the marker at startup.

Every persistent agent then shows **Update available** with **Volumes need
migrating to v0.7.0**. After the normal upgrade checks above, use Update or
Update all to migrate each agent's existing claims in place. The pod keeps
running and the PVC names and data are kept; after migration, the agent
shows **Restart pending**. Restart it when convenient. Task agents are
unaffected. Once the CRD has been changed or an agent's volumes have been
migrated, rollback below v0.7.0 is unsupported: roll forward. Don't
re-create records from the pre-upgrade AgentInstance backup (see Step 9).

**Upgrading to v0.4.0 (the `AgentInstance` migration):** AgentHive moves
every instance record from its `instance-<name>` Kubernetes ConfigMap into an
`AgentInstance` on its first start and logs `store: migrated instance ...`
per instance plus a summary. A `store: ERROR migrating` line means that
instance is hidden until the cause is fixed and AgentHive restarted: show it
to the user. The old ConfigMaps stay, labelled `agenthive.io/migrated=true`,
as v0.4.0's rollback path (step 9).

**Upgrading past v0.4.0:** on its first start AgentHive deletes those
ConfigMaps and logs `store: deleted old instance record ...` for each. If
the pod crash-loops with `found instance records ... that were never
migrated`, the install skipped v0.4.0 (or still has pre-v0.3.0 records):
roll back (step 9), upgrade to v0.4.0 first, and follow the error's advice.

Both `diff`s must print nothing: the same instances and saved configs as
before. **Exception, crossing v0.3.0:** the instances diff lists every
instance created before v0.3.0 as missing. That's expected (see the ground
rules), and it's the list to migrate: follow
[`agentic-migrate-v0.3.md`](agentic-migrate-v0.3.md) for each, then rerun
the diff; it must be empty again once all are migrated. Saved configs are
not affected and must match right away. Then check the external route as in
[`agentic-install.md`](agentic-install.md) step 7 (Ingress ADDRESS, or
HTTPRoute `Accepted=True`), if there is one.

**Update available on existing agents.** After the upgrade, every existing
agent shows *Update available — rendered by an older AgentHive* until it's
updated once. Nothing changes automatically. The installing agent should ask
the user: update all now? restart now? See
[docs/concepts/agent-lifecycle.md](docs/concepts/agent-lifecycle.md) (#290) for the full
lifecycle. Update re-renders and leaves the agent pod *Restart pending*;
buildkitd/registry restart immediately if their spec changed.

Post-upgrade actions agreed in step 4:

- **Agent-tools image:** tell the user to add it on the Harness page
  (Toolbox tab, then **Save**). Or, with their OK, do it through the API:
  read `GET /api/settings/harness-tool-images`, append the new entry with
  `isDefault: true` (set the old one to `false`), and `PUT` the whole list
  back.
- **Move existing agents to that image:** after the catalog is updated, use
  **Used by** on the Toolbox tab to select agents and move them to the new
  image. This also applies waiting chart and Harness settings changes. Keep
  **Restart now** off to leave active agents available; they show **Restart
  pending** until restarted. A stopped agent receives the move but stays
  stopped. The admin API can do the same with
  `POST /api/instances/move-toolbox-image` and the target catalog image name.
- **Toolbox catalog entries (v0.8.3):** new installs get Developer,
  Minimal and Kubernetes, with Developer as the default. Existing installs
  get Minimal and Kubernetes added once, keeping the current default; an
  entry an admin deletes stays deleted. If the cluster pulls through a
  registry mirror, mirror the Minimal and Kubernetes images too, or remove
  those entries from the Harness toolbox catalog.
- **Crossing v0.3.0:** migrate the instances created before it, with
  [`agentic-migrate-v0.3.md`](agentic-migrate-v0.3.md).
- **Agent runtime introduced:** for each instance the user chose in step 4,
  `PUT /api/instances/<name>?wait=true` with `{}` (re-renders it; the
  response shows `restartPending: true` once applied -- without `?wait=true`
  the upgraded AgentHive answers `202` before it's applied), then
  `POST /api/instances/<name>/restart`. Check
  the new pod is Ready and has an `agent-runtime-copy` init container (or
  an `agent-runtime` image volume), e.g.
  `kubectl -n <spec.namespace> get pod <spec.workloadName>-0 -o jsonpath='{.spec.initContainers[*].name}'`.
  Don't restart anything the user didn't pick.
- **Buildkit isolation (#296):** after upgrading to the release that
  contains this change, run Update on every agent with buildkit enabled.
  Until updated, the agent keeps the old privileged buildkitd in
  `hive-<id>` (not the new `hive-<id>-build` namespace) and shows the
  privileged buildkit warning. The build cache is *not* carried over to
  the new buildkitd — builds will need to re-cache. See
  [docs/concepts/agent-lifecycle.md](docs/concepts/agent-lifecycle.md) for the Update flow.
- Anything else the **Upgrade notes** listed as a manual step.

### Upgrading to v0.9.4

v0.9.4 puts the code-server IDE volume on the agent's storage class (#1170).
Before, it was created on the cluster's default class, and Kubernetes can't
change a claim's class, so affected agents fail their next Update with
`spec is immutable` until the claim is re-created. After the upgrade, run the
one-time script from the v0.9.4 checkout, dry run first:

```sh
export AGENTHIVE_URL=<the AgentHive URL> AGENTHIVE_NAMESPACE=<release namespace>
# AGENTHIVE_API_KEY: an administrator's API key, unless sign-in is off.
# Never print it or pass it on a command line.
hack/migrate-1170-code-server-pvc-class.sh           # lists affected agents
```

If it lists agents, tell the user which ones and that **their IDE data
(settings, extensions, files in the IDE's home) is lost**: running agents are
stopped and started again. Run `--apply` only after the user agrees, then run
the dry run again and check it prints "No agent needs changes."

### Capability catalog release

The capability catalog release introduces several changes that take effect
on the next Update of each affected instance:

- **Registry move.** If the agent has the registry capability, the next Update
  moves the registry Kubernetes Deployment out of `hive-<id>` into
  `hive-<id>-registry` (PSA `restricted`). Existing images in the registry
  are *not* carried over automatically, and the old registry PVC is deleted
  after the move. If you need to preserve images, copy them out with
  `skopeo` or `crane` before running Update. After the move, `REGISTRY_HOST`
  changes to `registry.hive-<id>-registry.svc:5000`.
- **Sandbox pod security is applied per agent.** Changing the sandbox's
  Pod Security setting (`restricted` by default, or `baseline`) no longer
  relabels every sandbox namespace at once: each affected agent shows
  **Update available**, and its `hive-<id>-sandbox` namespace gets the new
  level when that agent is updated.
- **Fleet key migration.** Legacy `harness.registry.*` fleet settings are
  migrated to `capability.registry.*` at startup. The old keys are no
  longer written after this release.
- **Capability-namespace defaults.** Harness → Capabilities → *Namespace
  defaults* sets the ResourceQuota and LimitRange of capability namespaces
  such as `hive-<id>-registry` (a definition can set its own
  `namespace.quota`). Changing them marks the affected agents **Update
  available**; the built-in values match what these namespaces got
  before.

### Agent CLIs from npm (v0.7.5)

From v0.7.5, Claude Code and Codex agents install their CLI from pinned npm
packages in an `agent-cli-install` init container when they start after the
upgrade (task agents on every run), instead of taking it from the
agent-runtime image. Before upgrading, check that agent pods can reach the
npm registry (`registry.npmjs.org`), or ask the user for a mirror and set it
afterwards with `PUT /api/settings/npm-registry`. Without registry access,
those agents stay in `Init:Error` with npm's error in their status.

### Multi-user upgrade

After upgrading, check core capabilities for **Newer built-in available**.
Review each skill difference and re-edit your version or revert to the
bundled skill.

If the release notes mention multi-user changes, the impact depends on your
`auth.mode`:

**`auth.mode: none` (almost no change).** Existing installs in `none` mode
see minimal impact:
- `auth.mode` must be set (add `auth.mode: none` if it isn't).
- Audit log lines appear on stdout for mutating calls and sensitive reads.
- `updatedBy`/`updatedAt` are recorded on instances, settings, credentials,
  repositories and custom skills (saved configs record `savedBy`), with
  `"none:"` as the actor.
- Instance routes now take the ID (`/api/instances/{id}/…`); name paths
  still work for one more release with a `Deprecation` header.
- Non-admin features (ownership, field gating, network isolation) have no
  effect in `none` mode — everyone is admin.

**Switching from `none` to `local`, `oidc`, or `proxy`.** This is where most
land:

- **Existing instances become "Unowned"** (`spec.owner: none:`). Only admins
  see them. Assign them to users with `PUT /api/instances/{id}/owner` or the
  **Change owner** button in the UI.
- **Existing credentials, repositories and saved configs become unowned and
  admin-only.** Users don't see them until an admin shares a credential or
  repository. Saved configs can't be shared.
- **Startup migration.** On first start, AgentHive adds IDs and owners to
  existing credentials (metadata and labels only; Kubernetes Secret data is never
  rewritten), repositories and saved configs (metadata only; files keep
  their names). It also fills credential IDs into instance specs that
  reference credentials by name. Errors on single objects are logged and
  never block startup.
- **`{name}` → `{id}` routes.** API clients must move to
  `/api/instances/{id}/…` paths. The `{name}` form still works for one
  release, only for the caller's own objects, with a `Deprecation` header.
  Scripts that create instances with `sshCredentialName`/`envCredentialNames`/
  `dockerConfigCredentialNames`/`restoreConfigFrom` should switch to the
  `…Id`/`…Ids` fields.
- **Field gating.** Non-admin users can't set hostname overrides, buildkit,
  the k8s sandbox, or a runtime class until an admin allows them in
  Settings → User field gating, and can only use the default agent image and
  tools images from the Harness catalog. The runtime-class default applies to every
  create.
- **Non-admin users no longer see Settings and Harness.** These pages are
  admin-only in `local`/`oidc`/`proxy` mode.
- **Switching auth modes can change every user's identity.** Before
  switching to `oidc` or `proxy`, set `auth.adminGroups` and/or
  `auth.adminUsers` for the identity provider; the local `admin` account
  cannot sign in in those modes, and the chart requires an admin mapping.
  Moving away from `local` leaves the local users Secret in place. Switching
  between `local` and `oidc`, `local` and `proxy`, or `oidc` and `proxy` with
  a different identity leaves resources under their old subjects. For
  example, `local:alice` and `jwt:<issuer>#<sub>` are different owners even
  for the same person. Users don't see their agents, credentials,
  repositories and saved configs until an admin moves them. After switching,
  have each user sign in once, then move their old subject's objects to the
  new one -- **Settings → Owners → Move to…**, or
  `POST /api/owners/rekey` ([API reference](docs/api/)) with `dryRun` first.
  OIDC and proxy JWT mode with the same issuer use the same identity, so
  those switches preserve ownership and API keys. When a switch changes
  identity, existing API keys stop authenticating and users must create new
  ones. Plan this with the user before switching; on
  an existing install, list the owners first (`GET /api/owners`) so you know
  which subjects need moving. See [Switching auth.mode](docs/admin/sign-in.md#switching-authmode)
  for the full guide.
- **Network policy setting (v0.7.2+).** The first start of v0.7.2 or later
  stores the live setting from `networkPolicy.mode` and
  `networkPolicy.ingressFrom`. From then on the stored setting wins: change
  the mode on the Settings page or with `PUT /api/settings/network-policy`.
  With `auth.mode: none`, restricted modes stay saved but the effective mode
  is open. Leaving **Restricted with Cilium** removes AgentHive's own
  `CiliumNetworkPolicy` objects and leaves foreign ones alone. **v0.7.7
  removed `networkPolicy.exposedPorts` and
  `networkPolicy.ciliumGatewayIngress`.** Their old defaults (`open`, `auto`)
  are ignored, so `--reuse-values` keeps working. Any other value (for
  example `exposedPorts: restricted` or `ciliumGatewayIngress: false`) makes
  Helm fail the upgrade and leave the release unchanged: check
  `helm get values "$REL" -n "$NS"` in step 2 and delete those keys from the
  values file before upgrading. An install that has run v0.7.2 or later
  already has its mode stored and needs no replacement value. When
  upgrading from before v0.7.2, set `networkPolicy.mode` explicitly to
  `open`, `restricted` or `restricted-cilium`; the removed values are no
  longer translated.
- **Internal TLS certificate source.** The built-in certificate remains
  active unless `tls.internal.certManager.issuerRef` is configured. Enabling
  cert-manager requires its CRDs to exist before Helm renders the chart. If
  the issued Kubernetes Secret has no `ca.crt`, set `caFrom` to the CA
  Kubernetes ConfigMap or Kubernetes Secret and key in the AgentHive namespace. On a source or CA change,
  AgentHive publishes old and new CAs to every managed agent namespace, waits
  five minutes after complete publication, switches the serving certificate,
  and retains both CAs for 24 hours before removing the old one. State resumes
  after a restart. To switch back with `--reuse-values`, explicitly set both
  `tls.internal.certManager.issuerRef=null` and
  `tls.internal.certManager.caFrom=null`; the cert-manager Kubernetes Secret remains
  after the switch and can then be removed by an administrator. See
  [Switch the certificate source](docs/admin/install.md#internal-tls-certificate-source).
- **Expect "Restart pending"** on existing instances after the first start,
  because the migration may have changed their chart output (e.g. filling in
  credential IDs). Nothing restarts by itself; restart them when convenient.
- **Rollback.** If you need to roll back, delete credentials and saved
  configs created after the upgrade first. The previous version lists them
  but can't use or delete them. Pre-upgrade objects keep working.

## Step 9: Rolling back

If verification fails and you can't fix it quickly, offer to roll back:

```sh
helm history "$REL" -n "$NS"
helm rollback "$REL" <previous-revision> -n "$NS" --wait --timeout 5m
```

Then repeat the step 8 checks against the old version. Restore the backed-up
values file too, so it matches what's running.

**Rolling back to v0.8.2 or older:** before running `helm rollback`, open
**Harness → Toolbox**, clear **Tools provided** on every toolbox entry, and
save. Those versions cannot read catalogs that contain command lists, which
would prevent agents from being created after rollback. To do it with the
API, read `GET /api/settings/harness-tool-images`, remove the `tools` field
from every entry, and `PUT` the list back.

**Rolling back from v0.4.0 across the `AgentInstance` migration** (to
v0.3.x) brings the old `instance-<name>` ConfigMaps back into use as they
were at migration time: edits made since are lost, and instances created
since are invisible to the old version (their namespaces keep running).
Tell the user before doing it, and list what would be affected:
`kubectl -n "$NS" get agentinstances` versus
`kubectl -n "$NS" get cm -l agenthive.io/migrated=true`. Once a release
after v0.4.0 has started, those ConfigMaps are gone and rolling back below
v0.4.0 isn't possible; rolling back to v0.4.0 itself still works.

**Rolling back below v0.7.0 after its CRD or volume migration** is
unsupported. Roll forward instead.

From v0.8.5, re-creating an `AgentInstance` record from a backup while its
original `hive-<id>` namespace exists makes the controller adopt that
namespace and update the agent. Releases before v0.8.5 delete the namespace
in this situation. If the namespace is already gone, the record creates a
fresh agent. This record-only file is not a recovery archive; follow the
[Back up and restore guide](docs/admin/backup-and-restore.md) for control-plane
recovery and its limits (issue #985). Deleting a live record to replace it
still deletes its agent; removing its `agenthive.io/teardown` finalizer first
doesn't help while AgentHive runs, because the controller adds it back at once.

Common problems:

| Symptom | Likely cause |
|---|---|
| New pod `ContainerCreating`, event `Multi-Attach error` | For a few seconds: normal, the old pod is releasing the volume. Stuck: target 0.1.0 on a multi-node cluster (issue #50). Patch to `Recreate` (step 7). |
| `conflict with "kubectl-patch" … .spec.strategy.type` | The old #50 workaround was applied and Helm 4 uses server-side apply. Rerun with `--force-conflicts` (step 7). |
| `ImagePullBackOff` on the new pod | Image override points at a tag that doesn't exist, or a private registry without `imagePullSecrets`. |
| `helm template`/`helm upgrade` fails with `auth.mode is required` | The target version requires `auth.mode` (#223). Add `auth:` / `mode: none` to the values file, which keeps the previous behavior (no login, everyone is admin). |
| `/api/version` still shows the old version | `image.tag` is still pinned in the values file. |
| Creating or editing an instance returns `400 no agent-runtime image configured` | No runtime image with a tag: set `instanceDefaults.runtimeImage` in the values file, or one on the Harness page (Toolbox tab → **Agent runtime**). |
| An agent pod is stuck in `Init:ImagePullBackOff` on `agent-runtime-copy` (or its `agent-runtime` volume) after a restart | The runtime image isn't pullable from the agent namespaces: a mirror is missing the tag, or the registry needs credentials. Fix the image, then restart the instance. |
| `helm template` fails after the upgrade notes said to rename a key | The old key is still in the values file next to the new one. |
| Creating or editing an instance hangs, or `kubectl get agentinstances` shows no PHASE long after the upgrade | The controller isn't running or lacks RBAC: look for `acquired lease` and RBAC errors (`agentinstances`, `leases`, `statefulsets` watch) in AgentHive's log. The chart's Role and ClusterRole grant them, so a values file or tooling that strips them breaks it. |
| The agent page's Status tab says *listing events in hive-…: … forbidden* | The ClusterRole lacks `events` `get`/`list` (added with the Status tab's live details, #42): a values file or tooling that manages RBAC outside the chart needs the rule. Everything else on the tab still works. |
| `helm upgrade` fails on the `CustomResourceDefinition` | The upgrading user can't create or update CRDs (step 1). |
| Scripts get `202` instead of a result from `POST`/`PUT`/`DELETE /api/instances...` | Expected since the asynchronous API: add `?wait=true` for the old synchronous behaviour, or follow `requestId` ([API reference](docs/api/)). |
| Instances missing from `/api/instances` | Crossing v0.3.0: instances created before it are expected to disappear until migrated (`agentic-migrate-v0.3.md`); AgentHive's log says "skipping legacy instance record". Otherwise: AgentHive is running in a different namespace than before (its store lives there). Check `-n`. |
| Update / Update all fails with `cannot patch "agent-sa" with kind ServiceAccount … forbidden`, agent `Degraded` | ClusterRole up to v0.5.4 missing `patch` verb on `serviceaccounts` (#305). Upgrade to the fixed release; agents recover on the controller's next retry (5s–10m backoff). If the hotfix ClusterRole/Binding was applied, delete both afterwards. |
| Creating an agent with a repository never finishes, clone Kubernetes Job `BackoffLimitExceeded` or clone pod `runAsNonRoot != true` / `No user exists for uid 1000` | v0.5.4 clone Kubernetes Job violates restricted PSA and has no passwd entry for uid 1000 (#306). Upgrade to the fixed release; stuck agents finish by themselves on the controller's next retry, or delete and recreate them. |

## Step 10: Report back

Tell the user:

- old → new version (chart and `/api/version`), namespace and release;
- where the values file is, what changed in it, and where the backup is;
- what the release notes required and what you did about each item;
- follow-ups left for them (Harness tools image, updating instances to pick up
  chart changes — existing agents show *Update available* until updated, which
  leaves them *Restart pending* — which instances still run the pre-agent-runtime
  layout until their next update and restart, anything else from the Upgrade notes);
- that instances and saved configs are all still there;
- the rollback command: `helm rollback <release> <previous-revision> -n <namespace>`.
