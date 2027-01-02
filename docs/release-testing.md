# Release testing

Every release candidate is tested against the full matrix below. The
`hack/release-smoke.sh` script drives the matrix and prints a markdown
pass/fail table.

When a row fails because an instance is `Degraded` or `Failed` (or a task
ends `Failed`/`Error`), the script logs the instance message and conditions,
container statuses, and up to 20 recent namespace Warning events before
cleanup. The table detail includes a sanitized summary truncated to 200
characters; full diagnostics stay in the local run log.

At the end of each row the script checks AgentHive's controller logs for
`Observed a panic` or `panic:` lines since that row began. A panic that names
one of the row's instance IDs, or names no instance, fails the row. Panics
that name another instance are noted without changing the row result. The final
`controller-panics` row reports the total panic count and observed instance
IDs.

GET requests reconnect the port-forward and retry for up to 60 seconds when
curl receives no HTTP response. HTTP error statuses are returned immediately.
If a create loses its response, the script looks up the exact requested agent
name for up to 60 seconds before deciding whether it may send the create once
more. Other writes are not repeated blindly: the script reconnects and checks
the resource state first, and fails with a diagnostic if it cannot establish a
safe outcome. A timeout on a long `wait=true` request triggers a `/healthz`
check before the script restarts the forward.

The `controller-restarts` summary row compares the AgentHive pod name, UID, and
`agenthive` container restart count captured at the start and end of each run.
It passes with `0 restarts` when unchanged, and fails with the restart count and
last termination reason/exit code or with `pod replaced` when the UID changed.
If either snapshot cannot be read, the row fails. Pre-upgrade and post-upgrade
phases are separate runs and each has its own comparison.

The script also scans for RBAC errors: lines matching `Failed to watch` or
`Failed to list` with `is forbidden`. These indicate a controller reflector
trying to watch a resource it doesn't have RBAC for (e.g. namespaces without
`watch` — see #419). The final `controller-rbac` row reports the total count
and the first offending line. If logs cannot be read, the row detail records
that fact.

## Marker ConfigMap

The script refuses to run unless the target cluster carries a marker
ConfigMap. This prevents accidental runs against production.

### One-time setup (each test cluster)

```sh
kubectl create configmap agenthive-test-cluster \
  -n kube-public \
  --from-literal=name=<cluster-name> \
  --dry-run=client -o yaml | kubectl apply -f -
```

`<cluster-name>` must match the value passed to `--cluster-name` on the
script command line.

**k8s-03:** `--from-literal=name=k8s-03`
**home-vmo-02:** `--from-literal=name=home-vmo-02` (already created; managed by the maintainer)

Production never receives a marker ConfigMap.

## Running on a test cluster (e.g. k8s-03)

```sh
hack/release-smoke.sh \
  --kubeconfig /path/to/kubeconfig \
  --cluster-name k8s-03
```

The script:

1. Verifies the marker ConfigMap.
2. Starts its own detached `kubectl port-forward` to the AgentHive
   Service (namespace `agenthive`, port 80) on a random free port.
3. Runs every row, prints the table, and exits non-zero on any FAIL.
4. Cleans up every instance it created (tracked by ID in a state file).

Use `--rows create-opencode-browser-off,auth-none` to exercise a subset.
Row names are validated before any cluster call: unknown names, empty names
(`a,,b`), and summary rows (`controller-panics`, `controller-restarts`,
`controller-rbac`) are
rejected immediately with the list of valid names. The summary rows are
always appended after the selected rows and cannot be selected with `--rows`.

If a row fails with an unrecoverable error after earlier rows have completed,
the script prints the results table of finished rows before exiting, so
partial results are not lost. Cleanup and settings restore still run.

## Test matrix

Rows are identified by the script's row names. Each row is run sequentially
unless `--rows` selects a subset.

| Row ID | Steps | Pass condition | Prerequisites | Time |
|---|---|---|---|---|
| `backup-restore` | **Manual; not run by `hack/release-smoke.sh`.** Prepare a backup with local users, credentials, definitions/templates, skills, and agent records. Restore it on an empty install; verify connected agents keep their pod UIDs and volumes, a missing namespace becomes **Not deployed**, and an interrupted restore can be finished. Also exercise a backup without secret values and review the final report. | Restored objects match expected contents, connected agents are not restarted, **Finish the restore** completes an interrupted write, and the report lists **no unknown objects**. | Empty install and a prepared encrypted backup with its passphrase | ~20 min |
| `agent-backup-restore` | **Manual; not run by `hack/release-smoke.sh`** (it needs a browser download and multipart uploads of a large file). Create a persistent agent and write marker files to its workspace, data and config volumes (one larger than 8 GiB if the storage allows). Back it up from the agent page (**Back up…**). Restore the file into a new agent (**New instance → From backup file**). Change the original agent's files, then roll it back (**Restore from backup…**). Repeat the rollback on a **Not deployed** agent after a control-plane restore (**Start → Fill the volumes from a backup file**). | Markers match the backup by sha256 after each restore; the rolled-back agent uses `-r<n>` claims and its old claims are gone; Stop, Start and Edit return `409` while a restore runs; the Not deployed agent reaches **Running** with the restored files. | A persistent agent; for the last step, an empty install and a control-plane backup | ~30 min |
| `create-opencode-browser-off` | POST with `agentType:opencode`, no `browser` entry, SSH repo and temporary `smoke-custom` skill. Poll to Running. Check spec, PSA, clone, and skills listed by `opencode debug skill` against mounted skill ConfigMaps. | `phase=Running`, spec matches request, namespace PSA=`restricted`, clone clean, every mounted skill is listed | SSH credential | ~2 min |
| `create-opencode-browser-on` | Same, with `capabilities.browser.web.external:true`. | `phase=Running`, namespace PSA=`restricted`, clone clean, every mounted skill is listed | SSH credential | ~2 min |
| `create-claude-browser-off` | POST with `agentType:claude`, no `browser` entry, SSH repo and temporary `smoke-custom` skill. | Same as opencode-browser-off; detail must say `claude: files present (loader not checked)` | SSH credential | ~2 min |
| `create-claude-browser-on` | Same, with `capabilities.browser.web.external:true`. | `phase=Running`, namespace PSA=`restricted`, clone clean, all mounted skill files present; Claude loader is not checked | SSH credential | ~2 min |
| `create-codex-browser-off` | POST with `agentType:codex`, no `browser` entry, SSH repo and temporary `smoke-custom` skill. | Same as opencode-browser-off, using `codex debug prompt-input` | SSH credential | ~2 min |
| `create-codex-browser-on` | Same, with `capabilities.browser.web.external:true`. | `phase=Running`, namespace PSA=`restricted`, clone clean, every mounted skill is listed | SSH credential | ~2 min |
| `create-pi-browser-off` | POST with `agentType:pi`, no `browser` entry, SSH repo and temporary `smoke-custom` skill. | Same as other browser-off rows; detail confirms the pi skill file and frontmatter are present (loader not checked) | SSH credential | ~2 min |
| `create-pi-browser-on` | Same, with `capabilities.browser.web.external:true`. | `phase=Running`, namespace PSA=`restricted`, clone clean, pi skill file and frontmatter are present | SSH credential | ~2 min |
| `create-buildkit` | POST with `capabilities.buildkit:{}`. | `phase=Running`, `hive-<id>-build` namespace exists, PSA=`privileged` | — | ~2 min |
| `create-registry` | POST with `capabilities.registry:{}`. | `phase=Running`, `hive-<id>-registry` namespace exists, `REGISTRY_HOST` set in agent. The built-in registry has no public surface in the capability catalog, so no route is expected. | — | ~2 min |
| `create-sandbox` | POST with `capabilities.k8s-sandbox:{}` and `capabilities.browser:{}` (agent has both sandbox and browser). | `phase=Running`, `hive-<id>-sandbox` namespace exists, agent container has SA token, browser sidecar does not; an exec failure (container missing, pod not running, etc.) fails the row with a clear message | — | ~2 min |
| `create-telegram` | POST with `capabilities.telegram:{}` and a throwaway env credential with dummy `TELEGRAM_BOT_TOKEN`/`TELEGRAM_CHAT_ID`. | `phase=Running`, telegram skill directory mounted in agent pod | — | ~2 min |
| `create-codeserver` | POST with `code-server.ide.external:true` and an explicit host under the configured domain. SKIP if no public domain/routing is configured. | `phase=Running`, an agent pod has the code-server sidecar container, route (HTTPRoute with matching configured parentRefs or Ingress) exists for the host, and the API's `codeServerUrl` contains that host | Public domain and routing settings | ~2 min |
| `create-terminal` | POST with `capabilities.terminal:{}`. | `phase=Running`, `spec.capabilities.terminal` is present | — | ~2 min |
| `create-web-share` | POST with `capabilities.web-share:{}`. | `phase=Running` | — | ~2 min |
| `create-opencode-all-caps` | POST with every compatible built-in capability from `GET /api/capabilities`. Chat is left out when the chat service is off. Settle 30 s. Check all containers. | `phase=Running`, all containers ready with 0 restarts after settle | — | ~3 min |
| `create-claude-all-caps` | Same for claude. | Same | — | ~3 min |
| `create-codex-all-caps` | Same for codex. | Same | — | ~3 min |
| `create-task` | POST with `mode:task`, LLM settings from `/api/settings/llm-endpoints`, and temporary `smoke-custom` skill. Poll to Succeeded; check that the completed task pod mounts every skill ConfigMap under its skills directory (a completed pod can't be exec'd into; the create-opencode rows check the same CLI's loader). | `phase=Succeeded`, `taskStatus=Succeeded`, `taskOutput` non-empty, every skill ConfigMap mounted | LLM endpoint + env credential | ~3 min |
| `edit-restart` | Create opencode, PUT `resourceLimitsMemory:3Gi`, POST restart. | `phase=Running`, `restartPending:false`, spec reflects change, pod UID changed | — | ~2 min |
| `stop-start` | Create opencode with buildkit + sandbox, put a Deployment (replicas 2) and a bare Pod into the sandbox, GET stop-preview, POST stop, assert `Stopped`, all sandbox Deployment/StatefulSet replicas 0, bare Pod still running; POST start, assert `Running`, replicas restored to 2. | `phase=Stopped` after stop, sandbox Deployments at 0, bare Pod alive, `phase=Running` after start, replicas restored | — | ~3 min |
| `create-empty-settings` | **Serial row — must run after other create rows, before `delete`, never alongside other sandbox/capability creates.** Back up `agent-settings`, remove all `k8sSandbox.*` and `capability.*` fleet keys, create sandbox (assert PSA=`restricted`, ResourceQuota defaults), create registry (assert Running), update sandbox with restart (label unchanged), restore settings, verify key names and checksum. | sandbox PSA=`restricted`, quota `pods=10`, registry `Running`, update OK, settings restored (keys+checksum match) | — | ~5 min |
| `restricted-no-presets` | **Serial row — runs after other create rows, before `delete`.** Save the ingress peers, switch to Restricted, create an opencode agent with every compatible capability, `egressPresets:[]`, and empty build egress, check health, then restore Open with the saved ingress peers. Cleanup restores Open on failure. | `phase=Running` with no agent or build presets; settings restored to Open | — | ~5 min |
| `restricted-sandbox-guard` | **Serial row — runs after other create rows, before `delete`.** Switch to Restricted, create an opencode agent with only the Kubernetes sandbox capability, verify the sandbox namespace has the `agenthive.io/egress-locked` label, then run kubectl inside the agent container (using the agent's own service account): create an egress NetworkPolicy (must fail with "AgentHive manages outbound traffic"), delete the managed default-deny-egress policy (must fail with "AgentHive manages this NetworkPolicy"), create an ingress-only NetworkPolicy (must succeed), delete that policy (must succeed). Restore the original agentEgress setting and verify the label is removed. | `phase=Running`; sandbox has `egress-locked: "true"`; egress create refused; managed policy delete refused; ingress create/delete OK; label removed after restore | — | ~5 min |
| `egress-proxy` | **Serial row — runs after other create rows, before `delete`.** Needs the egress proxy (Helm value `egressProxy.enabled=true`); skipped without it. Save the network settings, set the proxy mode to Optional and agent egress to Open, create an opencode agent with `egressProxy: true`, and check from inside its container: the proxy variables are set, `https://github.com` works, the same address without the proxy is blocked, and a private address is refused. Then set `egressProxy: false`, restart the agent, and check that the variables are gone and the web works directly. Restore the saved settings. | `phase=Running`; through the proxy 200, direct blocked, private address 403; after the switch back direct 200; settings restored | — | ~3 min |
| `upgrade-rerender` | Create 3 agents (opencode/claude/codex) with temporary `smoke-custom`, re-render Helm with previous release chart, POST update each, and recheck each agent's mounted skills. | Each `deployed`, `phase=Running`, no `applyError`, pruned resources gone, mounted skills pass the corresponding CLI check (Claude file fallback is labelled) | SSH credential, previous release tag | ~10 min |
| `update-all` | POST `/api/instances/update-all`. | `errors:0` if all outdated instances belong to this run; SKIP with reason otherwise | 2+ instances | ~1 min |
| `auth-none` | GET `/api/auth/config`, verify `mode:none`, GET `/api/auth/me`. | `role:admin` | `auth.mode:none` | ~1 min |
| `auth-local` | POST `/api/auth/login`, create with session cookie, verify non-admin isolation. | Login returns session, non-admin gets 404 on admin's instance | `auth.mode:local` | ~2 min |
| `agenthive-access-child-lifecycle` | With local auth, create an enabled orchestrator and verify its Secret-backed instance key; create task and persistent children through the key, exercise precheck limits and concurrent creates, verify forbidden child settings and saved-config restores, disable/rotate the key, transfer ownership with children, and reconcile after deleting the pod Secret. | Children have correct `parentId` and owner; only one concurrent create wins at the limit; disabled/rotated old keys return 401; missing Secret gets repaired without reading its value; ownership rollback restores parent and children | #460 code round B | ~15 min |
| `delete` | DELETE each instance this run created, wait for namespaces gone, poll for instance records gone. | API 404, `hive-<id>`, `-build`, `-sandbox` namespaces gone, no leftover records (polled, timeout 180 s) | — | ~30s |
| `controller-panics` | Summary row: scan full controller log for panics. | 0 panics | — | instant |
| `controller-restarts` | Summary row: compare the AgentHive pod UID and `agenthive` container restart count from the start and end of this phase. | No change; otherwise FAIL with restart details, pod replacement, or unreadable snapshot | — | instant |
| `controller-rbac` | Summary row: scan full controller log for `Failed to watch`/`Failed to list` with `is forbidden`. | 0 forbidden watch/list errors | — | instant |
| `ask-helper` | **Manual; not run by `hack/release-smoke.sh`.** Select a running helper agent, then run `node hack/ask-helper-questions.mjs --url <url>`. With sign-in, put the session cookie in `AGENTHIVE_COOKIE`; `--role user` asks the questions meant for a non-admin session. Read the answers: the script only looks for words. After the table it lists docs links whose page doesn't exist and answers that say a section was left out or omitted; the script exits non-zero only for missing docs pages — omitted sections are informational. | Every question answered within 60 s, answers correct, the unanswerable ones say so, no missing docs pages | Helper with a working model | ~15 min |

## Manual security checks

`hack/release-smoke.sh` does not run these browser and WebSocket checks.
Exercise both an AgentHive-protected Terminal URL routed through Ingress and a
Browser URL routed through HTTPRoute:

1. Open each URL while signed out. A page load redirects to AgentHive sign-in
   and returns to the requested agent path after login.
2. Sign in as a different user who cannot access the agent. The request is
   denied; it must not reach the terminal or browser upstream.
3. Sign in as an allowed user and open the terminal WebSocket. Send input and
   confirm the terminal works. Leave it quiet for more than two minutes, then
   send input again and confirm the session remains connected.
4. Open the Browser URL as the allowed user and verify browser traffic works.
5. Verify the instance password response omits the Terminal or Browser
   password while its URL uses AgentHive sign-in.

## Upgrade path: re-render row

The `upgrade-rerender` row exercises the upgrade path without requiring a
separate cluster. It:

1. Creates 3 agents (opencode/claude/codex, one with buildkit enabled).
2. Checks out the previous release chart via `git worktree` (default:
   the highest stable `v*` tag strictly below the running `/api/version`;
   for a `sha-*` dev build, the latest stable release, which is what users
   upgrade from).
3. Re-renders each agent's Helm release with the previous chart
   (user-supplied values only, no `--all`).
4. Triggers `POST /api/instances/{id}/update` for each agent.
5. Verifies: the previous chart produced a new deployed Helm revision, and
   the Update another one (chart *versions* can't be compared: a dev build
   and the last release usually share one); then Helm release `deployed`,
   phase `Running`, no `applyError`.
6. Runs a **generic prune check**: every object in the previous chart's
   manifest (taken right after the re-render) that isn't in the final
   manifest must no longer exist on the cluster. This catches leftover
   resources, e.g. the privileged buildkitd Deployment in `hive-<id>` that
   v0.5.4 moved to `hive-<id>-build` (#305).
7. Checks the mounted skill names after each update. Codex and opencode must
   report every ConfigMap-backed skill through their CLI diagnostics. Claude
   Code has no stable machine-readable listing, so its result is explicitly
   `claude: files present (loader not checked)` and only verifies readable,
   non-empty skill files with matching frontmatter names.

Evidence recorded: the previous tag, the new revisions, how many
previous-only objects there were (all must be gone), and a note when the two
charts render identically for these agents.

Rows that check skills create the temporary Harness custom skill
`smoke-custom` before creating agents and remove it afterward. If that name
already exists, the script restores its prior definition during cleanup.

## Two-phase mode (release lab)

For the release-lab cluster (home-vmo-02) the upgrade path spans a real
version change. The script supports three phases:

**Pre-upgrade** — run on the cluster while it's still on the previous
release:

```sh
hack/release-smoke.sh --kubeconfig /path/to/kubeconfig \
  --cluster-name home-vmo-02 \
  --namespace agenthive-home-vmo-02 \
  --phase pre-upgrade
```

This creates the upgrade-path agents and writes a state file. Each agent
ID is classified: agents that came up on the previous release (Helm
manifest saved and phase `Running` or `Succeeded`) go into `ids`; every
other registered agent goes into `recoverIds`, whether it never got a Helm
release or got stuck in one (v0.5.4's failed repo creates left
`pending-install` releases). The state file is needed for `--phase post-upgrade` or
`--phase cleanup`. Failed agents are kept on purpose so the post-upgrade
phase can test whether the new release recovers them. An aborted pre-upgrade
(error before rows finish, Ctrl-C, `die`) still cleans up everything
through the trap.

**Post-upgrade** — run after the cluster has been upgraded to the rc:

```sh
hack/release-smoke.sh --kubeconfig /path/to/kubeconfig \
  --cluster-name home-vmo-02 \
  --namespace agenthive-home-vmo-02 \
  --phase post-upgrade \
  --state /path/to/state.json
```

For each ID in `recoverIds`, the script polls `GET /api/instances/<id>`
until `phase=Running` (timeout default 600 s, `--recover-timeout`), because
the controller retries the install after the upgrade. Then runs the same
checks as `post-upgrade-update` (PSA, clone via `check_clone` which
includes `git status`). On timeout, tries one `POST /update?wait=true` and
reports "recovered only after Update" as a FAIL. For each ID in `ids`,
Updates each agent, runs full checks (phase, clone, PSA), and runs the
prune check against the saved pre-upgrade manifests. Then runs Update-all,
then the delete row, and cleans up.

**Cleanup** — delete agents from a pre-upgrade state file (e.g., when you
decide not to upgrade):

```sh
hack/release-smoke.sh --kubeconfig /path/to/kubeconfig \
  --cluster-name home-vmo-02 \
  --namespace agenthive-home-vmo-02 \
  --phase cleanup \
  --state /path/to/state.json
```

Deletes every agent in `ids` + `recoverIds` (same delete/wait helpers as
the delete row), removes the manifest directory, and prints what it
deleted.

## Release-lab procedure (home-vmo-02)

The release-lab cluster stays on releases only. At each rc:

1. Bring the lab to the **previous release** via `agentic-upgrade.md`
   (e.g. v0.5.1 → v0.5.4 if that's the previous release).
2. Run the pre-upgrade phase:
   ```sh
   hack/release-smoke.sh --kubeconfig /path/to/home-vmo-02.kubeconfig \
     --cluster-name home-vmo-02 \
     --namespace agenthive-home-vmo-02 \
     --phase pre-upgrade
   ```
3. Upgrade AgentHive to the rc via `agentic-upgrade.md` (release
   `agenthive-home-vmo-02`, namespace `agenthive-home-vmo-02`).
4. Run the post-upgrade phase:
   ```sh
   hack/release-smoke.sh --kubeconfig /path/to/home-vmo-02.kubeconfig \
     --cluster-name home-vmo-02 \
     --namespace agenthive-home-vmo-02 \
     --phase post-upgrade \
     --state /path/to/state.json
   ```
5. Leave the lab on the rc (or the final release if it's a stable
   release).

## How to read failures

| Symptom | Likely cause |
|---|---|
| Create timeout (`create, wait, or spec check failed`) | Cluster under capacity; retry after cleanup. |
| PSA label mismatch | Namespace labels not set by the chart; check chart version. |
| Clone check failed | Clone Job error (wrong PSA, missing SSH key); check `GET /api/instances/{id}/details`. |
| Pruned object remains | New chart didn't remove a resource the previous chart created; file a chart bug. |
| Task mode SKIP | The task's log shows a connection/auth error reaching the LLM endpoint (or the key variable is missing: see `--llm-key-env`). The full matrix is mandatory: name and explain every SKIP in the release PR. |
| Update-all SKIP | Foreign outdated instances exist; expected on shared clusters. |

## Script flags

| Flag | Description |
|---|---|
| `--kubeconfig FILE` | Kubeconfig for the target cluster (required). |
| `--cluster-name NAME` | Must match the marker ConfigMap (required). |
| `--namespace NS` | AgentHive namespace (default: `agenthive`). |
| `--rows LIST` | Comma-separated row names (default: all). Names are validated before any cluster call; summary rows (`controller-panics`, `controller-restarts`, `controller-rbac`) cannot be selected. |
| `--phase PHASE` | `all`, `pre-upgrade`, `post-upgrade`, or `cleanup`. |
| `--state FILE` | State file from `pre-upgrade` (required for `post-upgrade`/`cleanup`). |
| `--recover-timeout SECS` | Timeout for post-upgrade recovery (default: 600). |
| `--delete-record-timeout SECS` | Timeout for delete row record wait (default: 180). |
| `--request-timeout SECS` | Timeout for waiting API calls (create, update, restart, DELETE with `?wait=true`; default: 1200). Turns a stuck call into a FAIL row instead of hanging indefinitely. |
| `--prev-tag TAG` | Previous release tag for `upgrade-rerender`. |
| `--local-port PORT` | Port for port-forward (default: random). |
| `--ssh-credential NAME` | SSH credential name (default: `github-deploy-key`). |
| `--llm-credential NAME` | Env credential name (default: `homelab-creds`). |
| `--self-test` | Run offline unit tests. |
| `--test-force-degraded` | Test-only: add an OpenCode model limit that omits `output` to exercise failed-row diagnostics and cleanup. |
