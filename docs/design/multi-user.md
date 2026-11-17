# Design: multi-user support (admin and user roles)

> **Status: DRAFT, work in progress** for #111. Only the route table
> (section 2.2) is filled in so far. The other sections are outlines with
> a provisional recommendation, to be researched and argued properly.
> Nothing here is implemented.

Prerequisite done: #110 (instances live in `hive-<id>`; the name is
only a label; the store record is reserved before anything is created).

## Decisions and findings so far (paused 2026-11-17)

Decided (in the #110 work, and they carry over here):

- Instance namespace and k8s sandbox namespace are derived from a random
  12-character ID (`hive-<id>`, `hive-<id>-sandbox`); users never choose
  a cluster-scoped name. Done in #110.
- Default public hostnames are `hive-<id>-<suffix>.<domain>`, so the
  defaults of different users can't collide (overrides still can: #106).
- Pre-#110 instances are not supported in place; they're migrated with a
  runbook (#113), not kept working.

Findings:

- The route table (2.2) covers all 58 routes. Four read-only settings
  routes must stay readable by users (`domain`, `litellm-endpoints`,
  `harness-tool-images`, `harness-capability-labels`); every other
  settings route can be admin-only.
- Five routes are the most sensitive: the three exec-class ones
  (instance terminal, instance shell, saved-config edit-session shell),
  the browser proxy and the password read-back.

Open, to decide first when this resumes:

1. Instance names unique globally or per user. Per user forces the API
   from `{name}` to `{id}` routes (breaking). This decides sections 2.1
   and 3.
2. Authentication mode default on fresh installs (`none` vs `proxy`).
3. Credentials: shared admin credentials only, or personal ones too.
4. Whether admins can read users' saved configs (they hold logins).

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
- Upgrade: an explicit `auth.mode` chart value: `none` (today's
  behavior, everyone is admin, the default on upgrade so nothing breaks)
  or `proxy`. TODO: decide whether a fresh install should default to
  `proxy`.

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

All 58 routes registered in `internal/apiserver/server.go` as of
`8dacc0d`:

| Route | Level | Notes |
|---|---|---|
| `GET /healthz` | public | Probes. |
| `GET /api/version` | public | Harmless; the UI shows it. Could be `user`. |
| `GET /` (static UI) | public | The SPA itself; the API calls it makes are what's protected. |
| `GET /api/instances` | user (filtered) | Users see their own instances. Whether they also see others' read-only is open (section 3). Admins see all. |
| `POST /api/instances` | user | Records the caller as owner. Per-user limits (section 4). |
| `POST /api/instances/check` | user | Read-only precheck. Must not reveal *who* owns a taken name if names stay global. |
| `GET /api/instances/{name}` | owner | |
| `PUT /api/instances/{name}` | owner | Some fields stay admin-only even for owners? e.g. `runtimeClassName`, image overrides, resources beyond defaults. Open. |
| `DELETE /api/instances/{name}` | owner | |
| `POST /api/instances/{name}/restart` | owner | |
| `GET /api/instances/{name}/terminal/` | owner | **Most sensitive**: a live shell into the agent, with its credentials in env. |
| `GET /api/instances/{name}/browser/` | owner | Proxy logs in on the caller's behalf. |
| `GET /api/instances/{name}/password` | owner | Returns Basic-auth passwords. The one deliberate secret read-back. |
| `GET /api/instances/{name}/shell` | owner | `exec` into the pod. Same sensitivity as terminal. |
| `POST /api/instances/{name}/save-config` | owner | The saved config becomes owned by the caller. |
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
| `GET /api/settings/harness-capability-images` | admin | Harness page only. |
| `PUT /api/settings/harness-capability-images` | admin | |
| `GET /api/settings/harness-capability-resources` | admin | |
| `PUT /api/settings/harness-capability-resources` | admin | |
| `GET /api/settings/harness-capability-labels` | user | The Hive view (`HiveMap.jsx`) reads it to label capabilities, so users need it. |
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
| `GET /api/settings/litellm-endpoints` | user | Create dialog's LLM endpoint picker. Contains base URLs and model names, no keys (keys are credentials). |
| `PUT /api/settings/litellm-endpoints` | admin | |

Observations so far:

- Every `GET /api/settings/*` that a user-facing view reads must be
  `user`: `domain`, `litellm-endpoints`, `harness-tool-images` (create
  dialog) and `harness-capability-labels` (Hive view). The rest are
  admin-only.
- There are **three exec-class routes** (terminal, instance shell,
  saved-config edit-session shell), plus the browser proxy and the
  password read-back. These are the ones where an authorization bug means
  one user acting as another.
- Today's API addresses instances by **name**. If names become unique
  per user (section 3), `{name}` is ambiguous across users, and these
  routes have to move to `{id}` (or `{owner}/{name}`). That would be a
  breaking API change. Decide in section 3 before implementing the
  owner checks.

## 3. Ownership and visibility of agents

TODO. Provisional:

- `StoredSpec.Owner` (stable subject from the IdP, not the email) plus
  the namespace label `agenthive.io/owner` (hashed or sanitized; label
  values can't hold an email).
- Users see only their own instances; admins see all. Hive view and the
  Agents list are filtered by the same check.
- Names: open between globally unique (simple, no API change) and unique
  per user (friendlier, forces `{id}` routes).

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

TODO. Known so far: moving routes from `{name}` to `{id}` would be one,
if per-user names are chosen.

## Room for more roles

TODO.
