# Known gaps and next steps

Limitations that are known and accepted for now, and the natural fix for each.
Open issues on GitHub track work that's actually planned.

- `Create` is still not resumable in the sense of "pick up where it left
  off" -- a failed install (e.g. `cloneRepo`'s hook erroring on a bad SSH
  key) leaves a partial namespace/PVC/failed-Job behind with no Store
  record. What changed: a same-name retry no longer silently "succeeds"
  while skipping whatever failed (confirmed this used to happen for real,
  with an SSH key that failed to parse -- `ssh-keygen -y` itself rejected
  it, same error in total isolation from git/network, so not an
  AgentHive bug -- the retry landed on `ErrPartiallyProvisioned`
  instead of a `Running` instance with a silently empty, never-cloned
  workspace). `Create` now checks Helm's own release history
  (`Installer.HasReleaseHistory`) before attempting anything and refuses
  outright if history exists, rather than letting `InstallOrUpgrade`'s
  own `driver.ErrReleaseNotFound` check fall through to its *upgrade*
  branch -- which never re-runs a pre-install hook. The fix is "refuse
  clearly," not "actually resume": you still have to `Delete` first and
  retry clean. `Delete` itself needed a matching fix: it only ever
  checked the Store for whether an instance existed, which 404'd on
  exactly the namespace a failed `Create` leaves behind (no Store record
  was ever saved for it) -- the one case an admin most needs to delete to
  recover. It now also checks the namespace directly and proceeds if
  either exists.
- Toggling `codeServerEnabled` on an existing instance can fail the Helm
  upgrade outright (immutable `volumeClaimTemplates`) -- decide whether an
  instance needs the IDE at create time; recreate the instance to add it
  later.
- No credential rotation UI -- creating a credential with a name that
  already exists is a 409, not an overwrite. To rotate a key/token today:
  delete every instance's reference to it (Update with that field cleared),
  delete the credential, create a new one, re-attach. A "rotate in place"
  endpoint (replace a credential's Secret contents, leave its name/
  references alone) would be the natural fix.
- opencode.json / credential changes applied via Update don't trigger a pod
  restart -- the ConfigMap/Secret updates immediately, but opencode reads
  them at startup, not via a live watch. See the doc comment on
  `charts/agenthive-instance/templates/opencode-config-configmap.yaml`.
- Detaching a credential from an instance (Update with it cleared) doesn't
  delete that instance's now-orphaned ssh/env Secret -- it just stops being
  referenced in Helm values. Harmless (unused, inert) but not cleaned up.
- Per-instance `ResourceQuota`/`LimitRange` sizing is a single fleet-wide
  default (`instances.DefaultConfig`), not yet exposed per instance in the
  UI the way image/storage already are.
- No general pod log/event viewer for a *persistent* instance's own
  StatefulSet pod -- `kubectl logs`/`kubectl describe` in the instance's
  namespace is still the way to debug a stuck rollout there. (Task-mode
  instances now have one, narrowly: their captured output is a first-class
  field, shown in the dashboard's "View output" page -- see [Task mode](architecture.md#task-mode). A persistent instance's live container is also now reachable
  directly via [Raw container shell](architecture.md#raw-container-shell), which covers a lot of the
  same debugging need without a dedicated log-streaming UI.) The
  ServiceAccount already has `get`/`list` on `pods` and `get` on
  `pods/log`, added for task mode's own output capture -- a real
  always-on log-tail viewer would mostly be frontend work (a streaming
  endpoint + a scrollback UI) at this point, not a new RBAC grant.
- `Create` is not resumable: a failure partway through (namespace created,
  Helm install failed) leaves a partial namespace behind with no store
  record for it yet. `Update`/a manual retry after fixing the underlying
  issue cleans it up; there's no automatic rollback.
