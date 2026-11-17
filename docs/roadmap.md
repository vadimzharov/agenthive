# Known gaps and next steps

Limitations that are known and accepted for now, and the natural fix for each.
Open issues on GitHub track work that's actually planned.

- Toggling `codeServerEnabled` on an existing instance can fail the Helm
  upgrade outright (immutable `volumeClaimTemplates`) -- decide whether an
  instance needs the IDE at create time; recreate the instance to add it
  later. If it happens, the change stays saved and the instance shows
  `Degraded` with the error: turn code-server back off to recover. #40
  tracks a real fix.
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
  StatefulSet pod. The agent page's Status tab shows the latest change's
  steps and the `Applied`/`Ready` conditions (which step failed, and the
  workload's phase), but not pod-level detail -- init containers, waiting
  reasons, events (the rest of #42). `kubectl logs`/`kubectl describe` in
  the instance's namespace is still the way to debug a stuck rollout there. (Task-mode
  instances now have one, narrowly: their captured output is a first-class
  field, shown in the dashboard's "View output" page -- see [Task mode](architecture.md#task-mode). A persistent instance's live container is also now reachable
  directly via [Raw container shell](architecture.md#raw-container-shell), which covers a lot of the
  same debugging need without a dedicated log-streaming UI.) The
  ServiceAccount already has `get`/`list` on `pods` and `get` on
  `pods/log`, added for task mode's own output capture -- a real
  always-on log-tail viewer would mostly be frontend work (a streaming
  endpoint + a scrollback UI) at this point, not a new RBAC grant.
