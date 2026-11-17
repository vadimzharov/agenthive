# Agentic migration: instances created before v0.3.0

This file is written for an AI coding agent. Use it after upgrading
AgentHive from **v0.2.x or older to v0.3.0 or newer** (see
[`agentic-upgrade.md`](agentic-upgrade.md)). Follow the steps in order, one
instance at a time.

## Why this is needed

Since v0.3.0 (issue #110), every instance lives in its own namespace
`hive-<id>`, where `<id>` is random. Before, the namespace **was** the
instance name. AgentHive v0.3.0 no longer manages those older instances:

- they don't appear in the UI or in `GET /api/instances`;
- every API call on them returns `409` ("created by an AgentHive version
  before namespaces were decoupled from names");
- their namespaces, pods and volumes **keep running untouched**. Nothing is
  lost by the upgrade itself.

Migrating one means recreating it with the same settings (it lands in a new
`hive-<id>` namespace), copying its volumes across, and only then deleting
the old namespace.

## Ground rules

- **One instance at a time.** Finish and verify one before starting the next.
- **Ask before stopping an agent.** Step 3 stops the old pod: anything
  running in it (a long task, an open session) is interrupted. Confirm
  with the user per instance.
- **Never delete the old namespace before the new instance is verified**
  (step 8). It holds the only copy of the data until then.
- **Never handle secret values.** Don't read Secrets, don't call
  `GET /api/instances/{name}/password`, don't put passwords in requests. The
  new instance gets new generated passwords; the user reads them in the UI
  (copy-password button). Credential *names* (SSH, env, registry) are fine:
  they reference the shared credentials library, which the upgrade kept.
- Use the kubeconfig context the user names, and confirm it first.
- Tools needed on your side: `kubectl`, `curl`, `python3` (3.6+). Nothing
  else (no `jq`, no `join`).

## What gets migrated

| Old | New | How |
|---|---|---|
| Instance settings (agent type, images, capabilities, hostnames, credentials attached, skills, LLM settings, repos, sizes, resources) | same | Recreated from the old store record (step 2, step 5) |
| `config`, `data`, `workspace` volumes (logins, session history, project files) | same | Copied (step 6) |
| Restored-config volume (`<name>-config`, instances created with "restore saved config") | the new instance's `config` volume | Copied (step 6) |
| Public hostnames | same hostnames | Passed explicitly on create; old routes are removed first (step 3) |
| Basic-auth passwords | **new, generated** | User reads them in the UI |
| k8s sandbox namespace (`<name>-k8s-sandbox` or whatever was chosen) | a new, empty `hive-<id>-sandbox` | **Not copied.** Whatever the agent deployed there stays in the old sandbox namespace until the user deletes it (step 9) |
| buildkitd cache, bundled registry contents | empty | Not copied (caches/scratch). Optional, see step 6 |
| Task-mode instances | — | Not migrated: a finished task has nothing to resume. Note its output, then just clean up (step 9) |
| Storage class | the one currently set in Settings | If it differs from the old one, say so to the user before step 5 |

## Step 1: Inventory (read-only)

Set the AgentHive namespace and API URL. Without a public URL, port-forward:

```sh
AH_NS=agenthive
curl -s -m 2 http://127.0.0.1:18080/ >/dev/null && echo "port 18080 is already in use: stop that first, it may point at another cluster"
kubectl -n "$AH_NS" port-forward svc/agenthive 18080:80 >/dev/null 2>&1 &
API=http://127.0.0.1:18080/api
for i in $(seq 30); do curl -fsS $API/version >/dev/null 2>&1 && break; sleep 1; done   # wait for the port-forward
curl -fsS $API/version        # must be v0.3.0 or newer
```

If the port-forward dies later (it can, on long copies or a network
blip), the next `curl` fails with "connection refused": start it again with
the same command.

List the old records. They're `instance-<name>` ConfigMaps whose
`spec.json` has no `namespace` field:

```sh
for cm in $(kubectl -n "$AH_NS" get cm -l app.kubernetes.io/managed-by=agenthive -o name | grep '/instance-'); do
  kubectl -n "$AH_NS" get "$cm" -o jsonpath='{.data.spec\.json}' |
    python3 -c 'import json,sys; s=json.load(sys.stdin); print(s["name"], s.get("agentType"), s.get("mode") or "persistent", "OLD" if not s.get("namespace") else "new")'
done
```

For each OLD one, show the user: name, agent type, mode, whether its pod is
running (`kubectl -n <name> get pods`) and its volume sizes
(`kubectl -n <name> get pvc`). Agree on the order. Ask about task-mode
instances separately (they're cleaned up, not migrated).

## Step 2: Save the old record

For the instance being migrated:

```sh
NAME=<instance name>                  # also its old namespace
mkdir -p ./agenthive-migration
kubectl -n "$AH_NS" get cm "instance-$NAME" -o jsonpath='{.data.spec\.json}' > "./agenthive-migration/$NAME.spec.json"
kubectl -n "$AH_NS" get cm "instance-$NAME" -o yaml > "./agenthive-migration/$NAME.record.yaml"   # exact backup of the record
OLD_STS=$(kubectl -n "$NAME" get sts -o jsonpath='{.items[0].metadata.name}')
echo "$OLD_STS"
```

The record holds no secret values (by design), so keeping it locally is fine.

Build the create request from it. This keeps every setting the API accepts
on create, drops what's server-side state, and turns empty hostnames into
explicit `""` (an omitted hostname would get a new `hive-<id>-…` default
instead of staying empty):

```sh
python3 - "$NAME" <<'EOF'
import json, sys
name = sys.argv[1]
spec = json.load(open(f"./agenthive-migration/{name}.spec.json"))
drop = {"id", "namespace", "provisioning", "workloadName", "storageClassName",
        "restoredConfigFrom", "appliedCustomSkills", "createdAt", "updatedAt",
        "taskStatus", "taskOutput", "taskCompletedAt", "k8sSandboxNamespace"}
req = {k: v for k, v in spec.items() if k not in drop}
for host in ("ingressHost", "codeServerHost", "browserHost", "opencodeTerminalHost"):
    req[host] = spec.get(host) or ""
# Old single-repo fields are folded into "repos" by the server; send one form only.
if req.get("repos"):
    req.pop("repoUrl", None); req.pop("repoRef", None)
json.dump(req, open(f"./agenthive-migration/{name}.create.json", "w"), indent=2)
print(json.dumps(req, indent=2))
EOF
```

Show the request to the user. If the old instance cloned repositories, the
new one clones them again on create (needs the same SSH credential to still
work); the copied workspace then replaces that fresh clone in step 6.

## Step 3: Stop the old instance and free its name and hostnames

Confirm with the user, then:

```sh
# Stop everything in the old namespace (agent, buildkitd, registry).
for r in $(kubectl -n "$NAME" get sts,deploy -o name); do kubectl -n "$NAME" scale "$r" --replicas=0; done
kubectl -n "$NAME" wait --for=delete pod --all --timeout=180s

# Remove its public routes, so the new instance can take the same hostnames.
kubectl -n "$NAME" delete httproute,ingress --all --ignore-not-found

# Free the name: remove the old store record (backed up in step 2).
kubectl -n "$AH_NS" delete cm "instance-$NAME"
```

The old namespace, its Helm release and its volumes stay. Nothing is
deleted that step 2's backup and the volumes can't restore.

Until step 8, nothing is lost. To back out completely: roll AgentHive back
to the previous release (`helm rollback`), restore the record (`kubectl
apply -f ./agenthive-migration/$NAME.record.yaml`), and scale the old
StatefulSet back to 1. The routes come back the next time the instance is
edited.

## Step 4: Check the name is free

```sh
curl -sS -o /dev/null -w '%{http_code}\n' -X POST -H 'Content-Type: application/json' \
  -d @"./agenthive-migration/$NAME.create.json" $API/instances/check     # 204
```

A `409` means the record still exists; a `400` names the field the server
rejected (e.g. a credential or custom skill that no longer exists): fix the
request with the user.

## Step 5: Create the new instance, then stop it

```sh
# ?wait=true: answer only once the instance is provisioned (without it,
# AgentHive answers 202 right away and provisions it in the background).
curl -fsS -X POST -H 'Content-Type: application/json' \
  -d @"./agenthive-migration/$NAME.create.json" "$API/instances?wait=true" > "./agenthive-migration/$NAME.new.json"
NEW_NS=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["spec"]["namespace"])' "./agenthive-migration/$NAME.new.json")
NEW_STS=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["spec"]["workloadName"])' "./agenthive-migration/$NAME.new.json")
echo "$NEW_NS $NEW_STS"

# Let it come up once (proves the settings work), then stop it for the copy.
# (Not `kubectl rollout status`: the StatefulSet uses the OnDelete strategy,
# which rollout status refuses.)
kubectl -n "$NEW_NS" wait --for=condition=Ready pod/"$NEW_STS"-0 --timeout=600s
kubectl -n "$NEW_NS" scale sts/"$NEW_STS" --replicas=0
kubectl -n "$NEW_NS" wait --for=delete pod -l app="$NEW_STS" --timeout=180s
```

If the create fails (an error instead of the instance JSON), the instance
stays listed as `Failed` and AgentHive keeps retrying it. Delete it
(`curl -fsS -X DELETE "$API/instances/$NAME?confirm=true&wait=true"`), fix the
cause, and repeat this step. On AgentHive versions before the AgentInstance
controller, a failed create rolls itself back instead, and `?wait=true` is
ignored.

## Step 6: Copy the volumes

Pair each old volume with the new one by its **mount name** (`config`,
`data`, `workspace`). The PVC names can differ (the old workload may be
called `opencode` instead of `<agent>-01`, and standalone volumes are
prefixed with the release name), so read them from both StatefulSets:

```sh
kubectl -n "$NAME"   get sts "$OLD_STS" -o json > ./agenthive-migration/$NAME.old-sts.json
kubectl -n "$NEW_NS" get sts "$NEW_STS" -o json > ./agenthive-migration/$NAME.new-sts.json
python3 - "$NAME" <<'EOF'
import json, sys
name = sys.argv[1]
def claims(path):
    s = json.load(open(path))
    sts = s["metadata"]["name"]
    out = {}
    for t in s["spec"].get("volumeClaimTemplates", []):
        vol = t["metadata"]["name"]
        out[vol] = vol + "-" + sts + "-0"
    for v in s["spec"]["template"]["spec"].get("volumes", []):
        if "persistentVolumeClaim" in v:
            out[v["name"]] = v["persistentVolumeClaim"]["claimName"]
    return out
old = claims("./agenthive-migration/" + name + ".old-sts.json")
new = claims("./agenthive-migration/" + name + ".new-sts.json")
with open("./agenthive-migration/" + name + ".pairs", "w") as f:
    for vol in sorted(old):
        if vol in new:
            f.write(vol + " " + old[vol] + " " + new[vol] + "\n")
            print("copy   ", vol, old[vol], "->", new[vol])
        else:
            print("NO MATCH on the new side:", vol, old[vol])
for vol in sorted(set(new) - set(old)):
    print("new only (left as created):", vol, new[vol])
EOF
```

Expect `config`, `data` and `workspace`. Stop and ask the user about any
`NO MATCH` line.

Start one helper pod per side that mounts all of that side's volumes, with
the instance's own tools image (already on the cluster, has `tar`):

```sh
TOOLS=$(python3 -c 'import json,sys; s=json.load(open(sys.argv[1])); print(s["toolsImageRepository"]+":"+s["toolsImageTag"])' "./agenthive-migration/$NAME.spec.json")
helper() {  # <namespace> <pod name> <column: 2 = old claims, 3 = new claims>
  python3 - "$1" "$2" "$3" "$TOOLS" "./agenthive-migration/$NAME.pairs" <<'EOF' | kubectl apply -f -
import json, sys
ns, pod, col, image, pairs_file = sys.argv[1:]
pairs = [l.split() for l in open(pairs_file) if l.strip()]
vols = [(p[0], p[int(col) - 1]) for p in pairs]
print(json.dumps({
  "apiVersion": "v1", "kind": "Pod",
  "metadata": {"name": pod, "namespace": ns, "labels": {"app.kubernetes.io/managed-by": "agenthive-migration"}},
  "spec": {
    "restartPolicy": "Never",
    "terminationGracePeriodSeconds": 0,
    "containers": [{"name": "copy", "image": image, "command": ["sleep", "86400"],
                    "securityContext": {"runAsUser": 0},
                    "volumeMounts": [{"name": v, "mountPath": "/vol/" + v} for v, _ in vols]}],
    "volumes": [{"name": v, "persistentVolumeClaim": {"claimName": c}} for v, c in vols],
  }}))
EOF
}
helper "$NAME"   migrate-src 2
helper "$NEW_NS" migrate-dst 3
kubectl -n "$NAME"   wait --for=condition=Ready pod/migrate-src --timeout=300s
kubectl -n "$NEW_NS" wait --for=condition=Ready pod/migrate-dst --timeout=300s
```

`kubectl apply` prints `Warning: would violate PodSecurity "restricted"`
for both pods. That's expected: the namespaces only *warn* at `restricted`
and enforce `baseline`, which allows these pods (they run as root to keep
file ownership).

Copy each pair. The destination is emptied first, so the result is exactly
the old volume, including ownership, permissions, symlinks and dotfiles:

```sh
for vol in $(awk '{print $1}' ./agenthive-migration/$NAME.pairs); do
  echo "== $vol"
  kubectl -n "$NEW_NS" exec migrate-dst -- sh -c "find /vol/$vol -mindepth 1 -delete"
  kubectl -n "$NAME" exec migrate-src -- tar -C "/vol/$vol" -cf - . |
    kubectl -n "$NEW_NS" exec -i migrate-dst -- tar -C "/vol/$vol" -xpf -
  for side in "$NAME migrate-src" "$NEW_NS migrate-dst"; do
    set -- $side
    kubectl -n "$1" exec "$2" -- sh -c "cd /vol/$vol && echo \$(find . | wc -l) entries, \$(find . -type f -exec stat -c %s {} + | awk '{s+=\$1} END {print s+0}') bytes"
  done
done
```

The two lines per volume (old, then new) must be identical: same number of
entries and the same total bytes of file content. One exception: `tar`
can't copy Unix sockets (it prints `socket ignored`, e.g. code-server's
`code-server-ipc.sock`), so a volume with sockets shows that many fewer
entries on the new side. That's harmless: the program recreates its
socket when it starts. Don't compare `du`: block
usage differs between volumes even for identical content. Large workspaces
take a while, because the copy streams through your machine.

Optional, only if the user wants it: the bundled registry's images
(`<old release>-registry-data` → `<new release>-registry-data`) can be
copied the same way with a second pair of helper pods, after scaling the
new `<release>-registry` Deployment to 0. The buildkitd cache is never
worth copying.

Remove the helpers. The destination one must be gone before the agent
starts, because the volumes are ReadWriteOnce:

```sh
kubectl -n "$NAME"   delete pod migrate-src --wait=false
kubectl -n "$NEW_NS" delete pod migrate-dst
```

## Step 7: Start the new instance and verify

```sh
kubectl -n "$NEW_NS" scale sts/"$NEW_STS" --replicas=1
kubectl -n "$NEW_NS" wait --for=condition=Ready pod/"$NEW_STS"-0 --timeout=600s
curl -fsS $API/instances/$NAME | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["phase"], d["spec"]["namespace"], d.get("url"))'
```

The terminal and public URLs can return 502/503 for up to half a minute
after the pod is Ready, while ttyd starts. If you compare file ownership:
the agent pod normalizes it on every start (`fsGroup: 1000`, and opencode's
entrypoint chowns its config and data volumes to its own user), exactly as
the old pod did on each restart, so some owners and group-write bits
differ from the source after this start. That's expected; the copy itself
preserves them. Then check with the user, in the
UI (Agents → the instance):

- phase **Running**; the TTY tab shows the agent;
- the agent is still logged in and its session history is there (that's
  the `config`/`data` volumes);
- the project files are in `/workspace` (Shell tab, `ls /workspace`);
- the public URL(s) answer (they ask for the **new** password: copy it
  with the password button).

Only continue when the user confirms.

## Step 8: Delete the old namespace

With the user's explicit OK:

```sh
kubectl delete namespace "$NAME"
```

This deletes the old volumes for good (most storage classes delete the
disk with the claim).

## Step 9: Old k8s sandbox namespaces and task instances

- **Sandbox:** if the old record had `k8sSandboxEnabled: true`, its
  namespace (`k8sSandboxNamespace` in the record, often `<name>-k8s-sandbox`)
  still exists, with whatever the agent deployed in it. AgentHive no longer
  tracks it. Show the user what's in it (`kubectl -n <ns> get all`) and
  delete it only when they say so.
- **Task-mode instances:** show the user the task output from the saved
  record (`taskOutput` in `$NAME.spec.json`), then, with their OK, delete the
  record (`kubectl -n "$AH_NS" delete cm instance-$NAME`) and the namespace.

## Step 10: Report back

Per instance: old namespace → new namespace, volumes copied (file counts
and sizes), hostnames kept, what the user verified, and what's left for
them (new passwords, old sandbox namespaces they chose to keep). Keep the
`./agenthive-migration/` folder until the user no longer needs the backups.
Stop the port-forward you started in step 1.

## Migrating the agent you're running in

An agent can't migrate the instance it runs inside: step 3 stops its own
pod. If you were started from one of the instances being migrated, migrate
the others, then hand this runbook to an agent in an already-migrated
instance (or on the user's own machine) for the last one.
