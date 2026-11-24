# Release testing

Every release candidate is tested against the full matrix below. The
`hack/release-smoke.sh` script drives the matrix and prints a markdown
pass/fail table. A separate reviewer approves the design.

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
   Service (namespace `agenthive`, port 80).
3. Runs every row, prints the table, and exits non-zero on any FAIL.
4. Cleans up every instance it created (tracked by ID in a state file).

Use `--rows create-opencode-browser-off,auth-none` to exercise a subset.

## Test matrix

| # | Row | Steps | Pass condition | Prerequisites | Time |
|---|---|---|---|---|---|
| 1 | **Upgrade path** | (a) With k8s-03 on previous release, create 3 agents (opencode/claude/codex, browser off, SSH repo). (b) Upgrade AgentHive to rc. (c) `POST /api/instances/{id}/update` each. (d) `POST /api/instances/update-all`. (e) Verify each. | Each instance `phase=Running`, `applyError=""`, Helm release `deployed`. No agent `Degraded`. Resources dropped by new chart are gone from `hive-<id>-build`. | k8s-03 running previous release before upgrade. SSH credential. | ~15 min |
| 2 | **Create: opencode, browser off, SSH repo** | `POST /api/instances` with `agentType: opencode`, `browserEnabled: false`, `repos: [{url: "…"}]`, `sshCredentialId`. Poll to Running. `kubectl` check clone Job, PSA label, `exec git status`. | `phase=Running`, `cloneTargets` present, namespace PSA=`restricted`, clone Job `Complete`, `git status` clean in `/workspace`. | SSH credential (`github-deploy-key`). | ~2 min |
| 3 | **Create: claude, browser off, SSH repo** | Same as #2, `agentType: claude`. | Same as #2. | SSH credential. | ~2 min |
| 4 | **Create: codex, browser off, SSH repo** | Same as #2, `agentType: codex`. | Same as #2. | SSH credential. | ~2 min |
| 5 | **Create: opencode, browser on, SSH repo** | Same as #2, `browserEnabled: true`. | `phase=Running`, clone Job `Complete`, namespace PSA=`baseline`. | SSH credential. | ~2 min |
| 6 | **Create: claude, browser on, SSH repo** | Same as #5, `agentType: claude`. | Same as #5. | SSH credential. | ~2 min |
| 7 | **Create: codex, browser on, SSH repo** | Same as #5, `agentType: codex`. | Same as #5. | SSH credential. | ~2 min |
| 8 | **Buildkit** | Create opencode with `buildkitEnabled: true`, `registryEnabled: true`. Poll to Running. Check `hive-<id>-build` namespace exists with PSA=`privileged`. | `phase=Running`, build namespace exists, buildkitd pod Running, PSA=`privileged`. | SSH credential (optional). | ~2 min |
| 9 | **k8s-sandbox** | Create opencode with `k8sSandboxEnabled: true`. Poll to Running. Check `hive-<id>-sandbox` namespace. | `phase=Running`, sandbox namespace exists, RoleBinding `agent-sa-sandbox` present, PSA=`restricted`. | — | ~2 min |
| 10 | **code-server** | Create opencode with `codeServerEnabled: true`. Poll to Running. | `phase=Running`, code-server pod Running in namespace. | — | ~2 min |
| 11 | **opencode terminal** | Create opencode with `opencodeTerminalEnabled: true`. Poll to Running. | `phase=Running`, `terminalEnabled: true` in response. | — | ~2 min |
| 12 | **Task mode (LLM)** | Create opencode `mode: task`, `taskInstructions: "List files in /workspace"`, `llmBaseUrl` + `llmModels`, `envCredentialIds: [homelab-creds]`. Poll to `Succeeded`. | `phase=Succeeded`, `taskStatus=Succeeded`, `taskOutput` non-empty. | `homelab-creds` env credential with working LLM. | ~3 min |
| 13 | **Edit + restart** | Create opencode (no repo). `PUT /api/instances/{id}` with change (e.g. `resourceLimitsMemory: "3Gi"`). `POST /api/instances/{id}/restart`. Poll to Running. | `phase=Running`, `restartPending: false`, pod restarted (new UID or restart count). | — | ~2 min |
| 14 | **Delete: namespace gone** | After any row, `DELETE /api/instances/{id}?confirm=true`. Poll API for 404. `kubectl get ns hive-<id>` (and `-build`, `-sandbox` if applicable). | API returns 404, all namespaces gone (not Terminating). | — | ~30s |
| 15 | **Update all** | After upgrade (row 1), or with 2+ agents, `POST /api/instances/update-all`. | `errors: 0` in response, all `updated: true`. | 2+ instances. | ~1 min |
| 16 | **Auth: none mode** | `GET /api/auth/config` → `mode: none`. Create instance as above. | Auth works, `GET /api/auth/me` → `role: admin`. | k8s-03 with `auth.mode: none`. | ~1 min |
| 17 | **Auth: local mode** | `POST /api/auth/login`, then create instance with session cookie. Create non-admin user, verify they can't see admin's instances. | Login returns session, non-admin gets 404 on admin's instance. | k8s-03 with `auth.mode: local` (or test in separate run). | ~2 min |

## Upgrade path: re-render row

The `upgrade-rerender` row (row 1) is the script's way of exercising the
upgrade path without requiring a separate cluster. It:

1. Creates 3 agents (opencode/claude/codex, one with buildkit enabled).
2. Checks out the previous release chart via `git worktree`.
3. Re-renders each agent's Helm release with the previous chart.
4. Triggers `POST /api/instances/{id}/update` for each agent.
5. Verifies: Helm release `deployed`, phase `Running`, no `applyError`.
6. Runs a **generic prune check**: every object in the previous chart's
   manifest that isn't in the new manifest must no longer exist on the
   cluster. This catches leftover resources (e.g. privileged buildkitd
   Deployment in `hive-<id>-build` that the new chart removes).

## Two-phase mode (release lab)

For the release-lab cluster (home-vmo-02) the upgrade path spans a real
version change. The script supports two phases:

**Pre-upgrade** — run on the cluster while it's still on the previous
release:

```sh
hack/release-smoke.sh --kubeconfig /path/to/kubeconfig \
  --cluster-name home-vmo-02 \
  --namespace agenthive-home-vmo-02 \
  --phase pre-upgrade
```

This creates the upgrade-path agents and writes a state file. The state
file is passed to the post-upgrade phase.

**Post-upgrade** — run after the cluster has been upgraded to the rc:

```sh
hack/release-smoke.sh --kubeconfig /path/to/kubeconfig \
  --cluster-name home-vmo-02 \
  --namespace agenthive-home-vmo-02 \
  --phase post-upgrade \
  --state /path/to/state.json
```

This Updates each agent from the state file, runs Update-all, and cleans up.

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
| Task mode SKIP | LLM endpoint unreachable; not a release blocker. |
| Update-all SKIP | Foreign outdated instances exist; expected on shared clusters. |

## Script flags

| Flag | Description |
|---|---|
| `--kubeconfig FILE` | Kubeconfig for the target cluster (required). |
| `--cluster-name NAME` | Must match the marker ConfigMap (required). |
| `--namespace NS` | AgentHive namespace (default: `agenthive`). |
| `--rows LIST` | Comma-separated row names (default: all). |
| `--phase PHASE` | `all`, `pre-upgrade`, or `post-upgrade`. |
| `--state FILE` | State file from `pre-upgrade` (required for `post-upgrade`). |
| `--prev-tag TAG` | Previous release tag for `upgrade-rerender`. |
| `--parallel N` | Create-row parallelism (default: 1, sequential). |
| `--ssh-credential NAME` | SSH credential name (default: `github-deploy-key`). |
| `--llm-credential NAME` | Env credential name (default: `homelab-creds`). |
| `--self-test` | Run offline unit tests. |
