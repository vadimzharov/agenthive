# Design: multi-user support (admin and user roles)

> **Status: DRAFT, work in progress** for #111. The route table
> (section 2.2) and the naming decision (section 3) are settled. The other
> sections are outlines with a provisional recommendation, to be
> researched and argued properly. Nothing here is implemented.

Prerequisites done: #110 (instances live in `hive-<id>`; the name is
only a label; a name claim reserves it before anything is created) and
#135 (each instance is an `AgentInstance` CR named by its ID).

## Decisions and findings so far

Decided (in the #110 work, and they carry over here):

- Instance namespace and k8s sandbox namespace are derived from a random
  12-character ID (`hive-<id>`, `hive-<id>-sandbox`); users never choose
  a cluster-scoped name. Done in #110.
- Default public hostnames are `hive-<id>-<suffix>.<domain>`, so the
  defaults of different users can't collide (overrides still can: #106).
- Pre-#110 instances are not supported in place; they're migrated with a
  runbook (#113), not kept working.

Decided in this design:

- **Instance names are unique per user, and instance routes are keyed by
  ID** (`/api/instances/{id}/...`), 2026-11-19. Alice and Bob can each
  have a `dev`. See section 3 for the details and the rejected options.
  Breaking for API clients (see "Breaking changes").
- **`auth.mode` is required, with no default** (`proxy` or `none`),
  2026-11-19. See section 1. Breaking: existing installs must set
  `auth.mode: none` once.

Findings:

- The route table (2.2) covers all 64 routes. Four read-only settings
  routes must stay readable by users (`domain`, `llm-endpoints` and its
  `litellm-endpoints` alias, `harness-tool-images`,
  `harness-capability-labels`); every other settings route can be
  admin-only.
- Six routes are the most sensitive: the three exec-class ones
  (instance terminal, instance shell, saved-config edit-session shell),
  the browser proxy, the password read-back and the task log stream.

Open, to decide next:

1. Credentials: shared admin credentials only, or personal ones too.
   Personal ones raise the same name-clash question as instances
   (credentials and saved configs are addressed by `{name}` today).
2. Whether admins can read users' saved configs (they hold logins).
3. Proxy-header trust: how AgentHive tells the proxy's headers from a
   spoofed request (instance pods can reach its Service directly).

## Scope

Two roles, **admin** and **user** (see #111 for the definitions). Teams,
projects and custom roles are out of scope, but the design should leave
room for them (see "Room for more roles" at the end).

## 1. Authentication: who is the user?

Options: (a) trusted authenticating proxy + identity headers, (b) OIDC
in AgentHive, (c) local users/passwords, (d) Kubernetes TokenReview /
impersonation.

**Provisional recommendation: (a) first, designed so (b) can be added
later behind the same `Identity` type.**

- `docs/security.md` already tells admins to put an authenticating
  proxy in front, so most installs already have one.
- Trust model to write up: AgentHive must only accept identity headers
  from the proxy. Options: (1) the Service/HTTPRoute only reachable
  through the proxy plus a NetworkPolicy on AgentHive's pod allowing
  ingress only from the proxy; (2) a shared secret header the proxy
  adds; (3) mTLS between proxy and AgentHive. Note that the instance
  pods are in-cluster and can reach AgentHive's Service directly today,
  so (1) is required regardless (relates to #100).

### `auth.mode` has no default (decided)

**Decision (2026-11-19):** `auth.mode` is a required chart value with no
default: `proxy` (identity from the authenticating proxy's headers) or
`none` (today's behavior: no authentication, every caller is admin). The
chart fails at render time when it's unset:

```
$ helm upgrade agenthive charts/agenthive -n agenthive --reuse-values
Error: auth.mode is required: set it to "proxy" (recommended, see
docs/security.md) or "none" (no authentication, everyone is admin)
```

- Fails before anything is applied, so on an upgrade the running pod
  keeps serving; nothing flips silently either way. GitOps tools that
  render with `helm template` (Argo CD) fail visibly too.
- Existing installs keep today's behavior by adding `auth.mode: none`
  once. Breaking: `!` in the implementing PR's title and an
  `## Upgrade notes` entry, which `agentic-upgrade.md` picks up.
- Fresh installs have to choose; `docs/installation.md` and
  `agentic-install.md` recommend `proxy`.
- The binary takes it as `AGENTHIVE_AUTH_MODE` and refuses to start
  without it, so a hand-written Deployment can't skip the choice either.
  Local runs (`docs/development.md`) set `AGENTHIVE_AUTH_MODE=none`.
  (Provisional.)

Rejected:

- **Default `none`:** not breaking, but keeps an unauthenticated fresh
  install as the default, and multi-user only for those who find the
  setting.
- **Default `proxy`:** secure by default, but an upgrade that doesn't set
  the value switches an existing install to `proxy` and locks everyone
  out (every request `401`, or a pod that won't start) until a proxy and
  admins are configured.
- **`proxy` for fresh installs, `none` for upgrades, detected
  automatically** (Helm `lookup`, or existing `AgentInstance`s on first
  start): guesses wrong under `helm template`/GitOps, where `lookup`
  returns nothing, and makes the effective mode depend on cluster state
  instead of the values file.

## 2. Authorization: admin vs. user

### 2.1 Role assignment and enforcement

- **Role assignment (provisional):** an IdP group mapped to admin
  (`auth.adminGroups`), plus a static `auth.adminUsers` list as a
  bootstrap and break-glass option. Everyone else authenticated is a user.
- **Enforcement (provisional):** every route is registered through one
  helper that takes its required access level, e.g.
  `s.route("PUT /api/settings/domain", admin, s.handleSetDomainSettings)`.
  A route registered without a level fails at startup (or in a unit test
  that walks the mux), so a new route can't ship unchecked. Owner checks
  need the instance record, so `owner` routes resolve the instance once in
  middleware and pass it to the handler.
- The UI hides admin pages for users, but the server is the only
  enforcement point.

### 2.2 Route-by-route table

Levels:

- **public**: no identity needed.
- **user**: any authenticated user.
- **owner**: the instance's (or saved config's) owner, or an admin.
- **admin**: admins only.
- **user (filtered)**: any user, but the response contains only what they
  may see.

All 64 routes registered in `internal/apiserver/server.go` as of
`dad8876`. Instance routes are shown with `{id}`, the addressing decided
in section 3 (today they take `{name}`):

| Route | Level | Notes |
|---|---|---|
| `GET /healthz` | public | Probes. |
| `GET /api/version` | public | Harmless; the UI shows it. Could be `user`. |
| `GET /` (static UI) | public | The SPA itself; the API calls it makes are what's protected. |
| `GET /api/instances` | user (filtered) | Users see their own instances. Whether they also see others' read-only is open (section 3). Admins see all. `?name=<name>` narrows to the caller's own instance of that name (section 3). |
| `POST /api/instances` | user | Records the caller as owner. Per-user limits (section 4). |
| `POST /api/instances/check` | user | Read-only precheck. Names are per user (section 3), so a name clash is only ever with the caller's own instance. |
| `GET /api/instances/{id}` | owner | |
| `GET /api/instances/{id}/details` | owner | Pods, events and steps for the status panel. |
| `PUT /api/instances/{id}` | owner | Some fields stay admin-only even for owners? e.g. `runtimeClassName`, image overrides, resources beyond defaults. Open. |
| `DELETE /api/instances/{id}` | owner | |
| `POST /api/instances/{id}/restart` | owner | |
| `GET /api/instances/{id}/terminal/` | owner | **Most sensitive**: a live shell into the agent, with its credentials in env. |
| `GET /api/instances/{id}/browser/` | owner | Proxy logs in on the caller's behalf. |
| `GET /api/instances/{id}/password` | owner | Returns Basic-auth passwords. The one deliberate secret read-back. |
| `GET /api/instances/{id}/shell` | owner | `exec` into the pod (root, or the agent UID with `?user=agent`). Same sensitivity as terminal. |
| `GET /api/instances/{id}/logs` | owner | A task's pod log, snapshot or SSE stream. Sensitive: agent output can echo prompts, file contents and tokens. |
| `POST /api/instances/{id}/save-config` | owner | The saved config becomes owned by the caller. |
| `GET /api/saved-configs` | user (filtered) | Saved configs contain logins and session history, so they're per user (section 4). Admins see all? Open: an admin being able to read another user's Claude login is a real privacy question. |
| `DELETE /api/saved-configs/{name}` | owner | Owner of the saved config. |
| `POST /api/saved-configs/{name}/edit-session` | owner | Starts a pod with the tarball unpacked. |
| `DELETE /api/saved-configs/{name}/edit-session` | owner | |
| `GET /api/saved-configs/{name}/edit-session/shell` | owner | **Easy to miss**: another `exec` route, into the config-editor pod. Same sensitivity as the instance shell. |
| `POST /api/saved-configs/{name}/edit-session/save` | owner | |
| `GET /api/credentials` | user (filtered) | Names and kinds only (values are never returned). Users need the list for the create dialog. Whether they see admin-shared credentials is section 4. |
| `POST /api/credentials` | user? / admin | Depends on section 4: if users can have personal credentials, `user` (owned); otherwise admin. |
| `DELETE /api/credentials/{name}` | owner / admin | Same. |
| `GET /api/custom-skills` | user | Needed by the create dialog. |
| `POST /api/custom-skills` | admin (provisional) | Global library today. Per-user skills are a possible later extension. |
| `GET /api/custom-skills/{name}` | user | Content isn't secret. |
| `PUT /api/custom-skills/{name}` | admin (provisional) | Changing a skill marks it outdated on every instance using it, including other users'. |
| `DELETE /api/custom-skills/{name}` | admin (provisional) | |
| `GET /api/repositories` | user (filtered?) | Needed by RepoPicker. Global vs. per user is section 4. |
| `POST /api/repositories` | user? / admin | Section 4. |
| `PUT /api/repositories/{id}` | owner / admin | |
| `DELETE /api/repositories/{id}` | owner / admin | |
| `GET /api/agent-defaults` | user | Create dialog pre-fills images from it. |
| `PUT /api/agent-defaults` | admin | |
| `GET /api/agent-resource-defaults` | user | Not read by the dialog today, but harmless and useful. |
| `PUT /api/agent-resource-defaults` | admin | |
| `GET /api/runtime-classes` | user | Create dialog. |
| `GET /api/settings/harness-tool-images` | user | Create dialog reads the tools-image catalog. |
| `PUT /api/settings/harness-tool-images` | admin | |
| `GET /api/settings/harness-runtime-image` | admin | Harness page only. |
| `PUT /api/settings/harness-runtime-image` | admin | |
| `GET /api/settings/harness-capability-images` | admin | Harness page only. |
| `PUT /api/settings/harness-capability-images` | admin | |
| `GET /api/settings/harness-capability-resources` | admin | |
| `PUT /api/settings/harness-capability-resources` | admin | |
| `GET /api/settings/harness-capability-labels` | user | The Hive view (`HiveMap.jsx`) reads it to label capabilities, so users need it (the Harness page reads it too). |
| `PUT /api/settings/harness-capability-labels` | admin | |
| `GET /api/settings/harness-skills` | admin | |
| `PUT /api/settings/harness-skills` | admin | |
| `GET /api/settings/storage-class` | admin | |
| `PUT /api/settings/storage-class` | admin | |
| `GET /api/settings/domain` | user | Create dialog previews default hostnames from it (#110). |
| `PUT /api/settings/domain` | admin | |
| `GET /api/settings/routing` | admin | |
| `PUT /api/settings/routing` | admin | |
| `GET /api/settings/k8s-sandbox` | admin | Users only need to know whether the sandbox feature is allowed for them (section 5). |
| `PUT /api/settings/k8s-sandbox` | admin | |
| `GET /api/settings/llm-endpoints` | user | Create dialog's LLM endpoint picker (`InstanceDialog.jsx`). Contains base URLs and model names, no keys (keys are credentials). |
| `PUT /api/settings/llm-endpoints` | admin | |
| `GET /api/settings/litellm-endpoints` | user | Deprecated alias of `llm-endpoints`; same level. |
| `PUT /api/settings/litellm-endpoints` | admin | Alias. |

Observations so far:

- Every `GET /api/settings/*` that a user-facing view reads must be
  `user`: `domain`, `llm-endpoints` (and its alias),
  `harness-tool-images` (create dialog) and `harness-capability-labels`
  (Hive view). The rest are admin-only.
- There are **three exec-class routes** (terminal, instance shell,
  saved-config edit-session shell), plus the browser proxy, the
  password read-back and the task log stream. These are the ones where an
  authorization bug means one user acting as another, or reading another
  user's agent output.
- Instance routes move from `{name}` to `{id}` (section 3). The owner
  check is then one `Get` of the `AgentInstance` CR by ID and a
  comparison of `spec.owner` with the caller.

## 3. Ownership and visibility of agents

### 3.1 Names: unique per user, routes by ID (decided)

**Decision:** an instance name is unique among its owner's instances,
not globally. Every instance route addresses the instance by its ID,
which is already the `AgentInstance` CR's name and the root of every
cluster object name (`hive-<id>`):

```
POST /api/instances {"name":"dev", ...}  -> 201 {"id":"k7x2m9pq4rtz", "name":"dev", ...}
GET  /api/instances/k7x2m9pq4rtz/terminal/
GET  /api/instances?name=dev             -> the caller's own "dev" (0 or 1 items)
```

- **Name claim** becomes per owner: `agenthive-name-<owner-key>-<name>`,
  where `<owner-key>` is a short hash of the owner's stable subject
  (an email or IdP subject can't go into an object name as is). The
  claim's atomic-create, ownerReference and stale-claim rules from #110
  stay as they are. Two creates of `dev` by the same user still race to
  one winner and one `409`; creates of `dev` by different users both
  succeed.
- **Owner check** is `Get AgentInstance <id>`, compare `spec.owner` with
  the caller (or the caller is an admin). An unknown ID and someone
  else's ID both return `404`, so IDs can't be probed for existence.
- **Name lookup** for scripts and agents that only know a name:
  `GET /api/instances?name=<name>` filters the caller's own instances.
  An admin can add `&owner=<subject>` to look up someone else's.
- **Deprecated `{name}` alias for one release:** a path segment that
  isn't a known ID is resolved as a name among the caller's own
  instances, and the response carries a `Deprecation` header. IDs are
  tried first. If a user's agent happens to be named like another
  instance's ID, the alias resolves to that other instance, fails the
  owner check and returns `404`; it never reaches the other user's agent,
  and the user's own agent is still reachable by its ID. The alias is
  removed in the release after.
- **UI:** `web/src/lib/api.js` and the four pages that build instance
  paths (`AgentTerminalPage`, `AgentBrowserPage`, `ShellPage`,
  `TaskOutputPage`) switch to `instance.id`. The UI has no URL routing,
  so only the copied Terminal/WEB UI links from the Agents table (#217)
  change shape. Public hostnames are already ID-derived (#110) and don't
  change.
- **Uniqueness of overridden hostnames** stays global (they're DNS
  names); #106's warning covers it.

Rejected:

- **Globally unique names, keep `{name}` routes.** No API change, but a
  second user's `dev` is a `409`, and clashes become routine once agents
  create agents (#186) and templates create agents from just a name
  (#105): every user's agents would be called `worker-1` or `reviewer`,
  and agents would need suffix-and-retry logic.
- **Per-user names with both `{name}` and `/by-id/{id}` routes
  permanently.** Not breaking, but two addressing schemes to secure and
  test on every owner-gated route, the most sensitive code in this
  design.
- **`{owner}/{name}` paths** (as in Coder's `owner/workspace`): readable,
  but owners are emails or IdP subjects, awkward in a path, and an
  owner change (section 3.2) would change the URL.

This also settles the "CR name" open question in
[`operator.md`](operator.md): it stays the ID.

### 3.2 Ownership and visibility

TODO. Provisional:

- `spec.owner` on the `AgentInstance` (stable subject from the IdP, not
  the email, which can change) plus the namespace label
  `agenthive.io/owner` (hashed; label values can't hold an email).
- Users see only their own instances; admins see all. Hive view and the
  Agents list are filtered by the same check.

## 4. Shared resources

TODO. Provisional:

- **Credentials**: admin-managed shared credentials that users can
  *attach* but never read (already true: values are write-only), plus
  personal credentials owned by a user. "Never round-trip secrets"
  (AGENTS.md) holds either way.
- **Saved configs**: per user (they hold logins and session history).
- **Custom skills, repositories**: global, admin-managed, to start.
- **Limits** (instance count, CPU/memory per user): later, but reserve
  the setting shape now.

## 5. Kubernetes-side isolation

TODO. Notes:

- AgentHive's ServiceAccount stays the only identity that talks to the
  cluster; users never get kube credentials.
- #110 already removed user-chosen namespace names (instance and
  sandbox both derived from the ID).
- Cross-user traffic between instance namespaces: NetworkPolicies (#100).
  Instance pods can currently reach AgentHive's own Service, which
  matters for the proxy-header trust model (section 1).

## 6. Audit

TODO: log the acting user on every mutating call (relates to #1).

## 7. Survey

TODO: Coder, Gitpod/Ona, JupyterHub, Backstage, Argo CD RBAC.

## Follow-up implementation issues

TODO, once the open decisions above are settled.

## Breaking changes

TODO. Known so far:

- **`auth.mode` must be set** (section 1). An upgrade without it fails at
  render time, changing nothing. Set `auth.mode: none` to keep today's
  behavior.
- **Instance routes move from `{name}` to `{id}`** (section 3.1). API
  clients that build `/api/instances/<name>/...` paths must switch to the
  `id` from `GET /api/instances` (or `?name=`). `{name}` keeps working
  for one release with a `Deprecation` header. Copied Terminal links from
  before the upgrade stop working once the alias is removed.

## Room for more roles

TODO.
