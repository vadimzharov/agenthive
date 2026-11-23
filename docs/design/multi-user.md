# Design: multi-user support (admin and user roles)

> **Historical design record.** Current behavior is documented in
> [`docs/security.md`](../security.md) and
> [`docs/architecture.md`](../architecture.md). Some statements in this
> file reflect the original design and may no longer match the
> implementation.

> **Status: design complete, for review** (#111). Every open question
> from the issue has a decision recorded below. Nothing here is
> implemented; the follow-up issues at the end carry the work.

Prerequisites done: #110 (instances live in `hive-<id>`; the name is
only a label; a name claim reserves it before anything is created) and
#135 (each instance is an `AgentInstance` CR named by its ID).

## Decisions at a glance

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
- **Authentication: local accounts and an authenticating proxy first,
  OIDC later**, all producing one `Identity`, 2026-11-19 (section 1.1).
- **`auth.mode` is required, with no default** (`local`, `proxy` or
  `none`), 2026-11-19 (section 1.2). Breaking: existing installs must set
  `auth.mode: none` once.
- **Local accounts are an htpasswd Secret** (bcrypt only), with an
  initial admin created by the binary and a UI Users page as a later
  phase, 2026-11-19 (section 1.3).
- **Proxy mode verifies a signed JWT** (`issuerURL` + `audience`), with a
  shared-secret fallback for header-only proxies, 2026-11-19 (section 1.4).
- **No caller credential ever reaches an agent pod,** and auth cookies
  are host-only, 2026-11-19 (section 1.5). Found in the code: the
  terminal proxy forwards the browser's `Cookie` header today; fixed
  independently in #222.
- **Credentials are personal, plus admin-shared** ones that disclose
  their value to whoever attaches them; routes move to `{id}`;
  existing credentials become admin-owned and unshared, 2026-11-19
  (section 4.2). Repositories follow; saved configs are personal only
  (4.3).
- **Admins reach every user's agents and saved configs, audited**,
  2026-11-19 (section 3.3).
- **Users see only their own agents**; admins see all and can transfer
  ownership, 2026-11-19 (section 3.2).
- **State stays in-cluster, no database**; each new piece of state maps to
  a Kubernetes object, 2026-11-19 (section 8).
- **Audit: JSON lines on stdout, plus `updatedBy`/`updatedAt` stamps**
  on settings and resources, 2026-11-19 (section 6).
- **A baseline NetworkPolicy per instance namespace** (deny ingress from
  other `hive-*` namespaces) in `local`/`proxy` mode; residual risk on
  non-enforcing CNIs accepted and documented, 2026-11-19 (section 5.3).
- **Owner-settable fields are split** into free, admin-curated lists
  (images, runtime class) and admin-only unless allowed (hostname
  overrides, buildkit, k8s sandbox), 2026-11-19 (section 3.4).

Findings:

- The route table (2.2) covers all 64 existing routes, plus the four
  this design adds (`/api/auth/login`, `/logout`, `/me`, and the owner
  transfer). Four read-only settings
  routes must stay readable by users (`domain`, `llm-endpoints` and its
  `litellm-endpoints` alias, `harness-tool-images`,
  `harness-capability-labels`); every other settings route can be
  admin-only.
- Six routes are the most sensitive: the three exec-class ones
  (instance terminal, instance shell, saved-config edit-session shell),
  the browser proxy, the password read-back and the task log stream.

Open: none. The follow-up issues are #223–#231 (see the end).

## Scope

Two roles, **admin** and **user** (see #111 for the definitions). Teams,
projects and custom roles are out of scope, but the design should leave
room for them (see "Room for more roles" at the end).

## 1. Authentication: who is the user?

Options from #111: (a) trusted authenticating proxy + identity headers,
(b) OIDC in AgentHive, (c) local users/passwords, (d) Kubernetes
TokenReview / impersonation.

**Decision (2026-11-19): (c) local accounts and (a) proxy first, (b)
OIDC later, all behind one `Identity` type.** Local accounts exist so
AgentHive can be installed and tried without first setting up an IdP;
the proxy mode is for installs that already have SSO. (d) is rejected:
users would need Kubernetes credentials, which section 5 rules out.

### 1.1 One question per request, several authenticators

Every request first answers "who is this?". An *authenticator* answers
it and produces the same value whatever the mode:

```go
type Identity struct {
    Subject string   // stable, mode-prefixed: "local:alice", "jwt:<iss>#<sub>", "header:alice@example.com"
    Email   string
    Name    string
    Groups  []string
    Via     string   // "local", "proxy-jwt", "proxy-secret", "api-key", "none"
}
```

Everything after that (role, route check, owner check) only ever sees
the `Identity`, so a new mode never touches authorization code.

| `auth.mode` | Who shows the login page | Where accounts live | What AgentHive stores |
|---|---|---|---|
| `none` | nobody | nowhere | nothing; every caller is admin (today's behavior) |
| `local` | AgentHive's own login page | an htpasswd Secret (1.3) | the htpasswd Secret, a session signing key |
| `proxy` | the proxy, redirecting to the IdP | the IdP | a user record per person, created on first visit |
| `oidc` (later) | AgentHive, redirecting to the IdP | the IdP | the same user record, plus its own session cookie |

API keys (#186) are an authenticator that works alongside any mode:
`Authorization: Bearer ahk_…`, recognised by the prefix, looked up
(hashed) in AgentHive's own store, mapping to an owner and a narrower
scope. They are how agents call the in-cluster Service directly.

**User records.** In `proxy` (and later `oidc`), AgentHive creates a
record the first time it sees a subject (subject, email, name, first and
last seen). Nothing is pre-created; adding a person means allowing them
in the IdP or proxy. The record is what ownership, an admin Users list
and "transfer this agent" point at. Removing someone in the IdP leaves
their agents owned by their subject until an admin reassigns or deletes
them.

**Subjects are prefixed by mode**, so `local:alice` and a proxy user
`alice` are different people. Changing `auth.mode` (for example `local`
to `oidc` later) therefore changes everyone's subject; existing agents
are reassigned with the admin owner-transfer action (section 3.2), not
matched up by name.

### 1.2 `auth.mode` has no default (decided)

**Decision (2026-11-19):** `auth.mode` is a required chart value with no
default: `local`, `proxy` or `none` (`oidc` later). The chart fails at
render time when it's unset:

```
$ helm upgrade agenthive charts/agenthive -n agenthive --reuse-values
Error: auth.mode is required: set it to "local" (built-in accounts, the
simplest start), "proxy" (an authenticating proxy, see docs/security.md)
or "none" (no authentication, everyone is admin)
```

- Fails before anything is applied, so on an upgrade the running pod
  keeps serving; nothing flips silently either way. GitOps tools that
  render with `helm template` (Argo CD) fail visibly too.
- Existing installs keep today's behavior by adding `auth.mode: none`
  once. Breaking: `!` in the implementing PR's title and an
  `## Upgrade notes` entry, which `agentic-upgrade.md` picks up.
- Fresh installs have to choose. `docs/installation.md` and
  `agentic-install.md` lead with `local` for trying it out and `proxy`
  for SSO.
- The binary takes it as `AGENTHIVE_AUTH_MODE` and refuses to start
  without it, so a hand-written Deployment can't skip the choice either.
  Local runs (`docs/development.md`) set `AGENTHIVE_AUTH_MODE=none`.
  (Provisional.)

Rejected:

- **Default `none`:** not breaking, but keeps an unauthenticated fresh
  install as the default, and multi-user only for those who find the
  setting.
- **Default `proxy` (or `local`):** secure by default, but an upgrade
  that doesn't set the value switches an existing install's behavior and
  locks everyone out until it's configured.
- **A secure mode for fresh installs and `none` for upgrades, detected
  automatically** (Helm `lookup`, or existing `AgentInstance`s on first
  start): guesses wrong under `helm template`/GitOps, where `lookup`
  returns nothing, and makes the effective mode depend on cluster state
  instead of the values file.

### 1.3 `local` mode: htpasswd in a Secret (decided)

```yaml
auth:
  mode: local
  local:
    usersSecret: agenthive-local-users   # key "htpasswd": alice:$2y$10$…
    adminUsers: [admin]                  # htpasswd has no groups; roles live here
```

Trying it out:

```sh
helm install agenthive charts/agenthive -n agenthive --set auth.mode=local
kubectl -n agenthive get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d
```

Adding a user:

```sh
htpasswd -nbB bob 's3cret' >> users.htpasswd
kubectl -n agenthive create secret generic agenthive-local-users \
  --from-file=htpasswd=users.htpasswd --dry-run=client -o yaml | kubectl apply -f -
```

- **Initial admin, created by the binary.** If `usersSecret` doesn't
  exist on first start, AgentHive creates it with `admin:<bcrypt>` and
  writes the generated password to `agenthive-initial-admin` (the Argo CD
  `argocd-initial-admin-secret` pattern), which the admin can delete
  once they've changed it. Not generated by the chart: `randAlphaNum`
  would change on every `helm template`/GitOps render. The password is
  read with `kubectl`, never shown by AgentHive (AGENTS.md: "Never
  round-trip secrets").
- **bcrypt only.** MD5, SHA1 and `crypt` lines are rejected at load, with
  a log line naming the user (not the hash).
- **Read through the API with a watch,** not a mounted file, so adding or
  removing a user takes effect immediately rather than after the kubelet's
  sync delay. Needs `watch` on Secrets in AgentHive's own namespace (a
  Role addition; the ClusterRole has `get/list/create/update` only).
- **Login:** the SPA shows a login form, `POST /api/auth/login` checks
  the bcrypt hash and sets a session cookie; `POST /api/auth/logout`
  clears it; `GET /api/auth/me` returns the caller's identity and role
  for the UI. Login is rate-limited per username and per client address,
  and failures are logged without the attempted password.
- **Session cookie:** HMAC-signed, `HttpOnly`, `Secure`, `SameSite=Lax`,
  host-only (1.5), 12h lifetime (provisional). It carries the username,
  expiry and a fingerprint of the user's current hash, so changing a
  password or removing the user ends their sessions with no session
  store. The signing key is a Secret AgentHive creates on first start;
  deleting it logs everyone out. `Secure` cookies still work over
  `kubectl port-forward`, since browsers treat `http://localhost` as a
  secure context.
- **Later phase (own issue):** a Users page where admins add users and
  reset passwords and users change their own, editing the same Secret.
  Opt-in (`auth.local.manageInUI`), because if Helm or GitOps also owns
  the Secret, the next sync reverts UI edits.

Rejected:

- **Users managed only in the UI** (Argo CD-like accounts): more API
  surface up front, and nothing to manage users with before the UI
  exists; htpasswd upgrades to a UI later without a format change.
- **Bundling Dex with static passwords:** OIDC from day one, but a second
  component to deploy, its users are still a config file, and AgentHive
  would need its OIDC client first.
- **MFA, password policies, self-service reset:** out of scope for local
  mode by design; installs that need them use `proxy`/`oidc`.

### 1.4 `proxy` mode: verify, don't trust (decided)

The threat: instance pods run agent code (possibly prompt-injected) and
can reach AgentHive's Service directly. With plain identity headers,

```sh
curl -H 'X-Forwarded-User: admin@example.com' http://agenthive.agenthive.svc/api/settings/...
```

from an agent pod would be an admin request. So in `proxy` mode,
identity headers are only accepted with proof, under one of two
`auth.proxy.trust` settings:

```yaml
auth:
  mode: proxy
  proxy:
    trust: jwt            # or: sharedSecret
    jwt:
      header: Authorization        # "Bearer <token>"; or X-Pomerium-Jwt-Assertion, Cf-Access-Jwt-Assertion
      issuerURL: https://sso.example.com/realms/x
      audience: agenthive          # the proxy's client ID / the app's AUD tag
      claims: {subject: sub, email: email, name: name, groups: groups}
    sharedSecret:
      userHeader: Remote-User
      emailHeader: Remote-Email
      groupsHeader: Remote-Groups
      header: X-AgentHive-Proxy-Auth
      existingSecret: agenthive-proxy-secret   # key "secret"
    adminGroups: [hive-admins]
    adminUsers: [alice@example.com]            # bootstrap / break-glass
  networkPolicy:
    enabled: false
```

**`jwt` (recommended).** The proxy forwards a signed token; AgentHive:

1. Fetches `<issuerURL>/.well-known/openid-configuration` and its JWKS
   (public keys), caches them, and refetches on an unknown `kid`.
2. Per request, checks the signature against the `kid`'s key, `iss` ==
   `issuerURL`, `aud` == `audience` (so a token the same IdP issued for a
   different app is refused), and `exp`. Any failure is `401`, with the
   reason in the log (`aud mismatch: got X, want Y`) for debugging.
3. Maps the configured claims to the `Identity`.

| Proxy | Token header | Issuer |
|---|---|---|
| oauth2-proxy | `Authorization: Bearer <id_token>` (`--pass-authorization-header`) | the IdP |
| Pomerium | `X-Pomerium-Jwt-Assertion` | Pomerium |
| Cloudflare Access | `Cf-Access-Jwt-Assertion` | the team domain; `aud` is the app's AUD tag |

A forged header or token from an agent pod fails the signature check,
whatever the network allows. `oidc` mode later reuses this verifier
as is: it only adds the redirect, the callback, a session cookie and
logout. Tokens are checked at WebSocket upgrade; an open terminal isn't
cut when the token expires later (acceptable; noted in
`docs/security.md`).

**`sharedSecret` (fallback)** for proxies that only send plain headers
(Authelia, Tailscale, a basic Traefik forwardAuth). The proxy adds a
random 32-byte value in `X-AgentHive-Proxy-Auth`; AgentHive reads the
identity headers only when it matches (constant-time compare), and
treats the request as unauthenticated otherwise. Weaker: one static
value, which leaks if anything logs request headers, rotated by hand.
The proxy must also strip client-supplied copies of the identity
headers (most do by default).

**`networkPolicy.enabled`** adds a NetworkPolicy on AgentHive's pod
allowing ingress only from configured proxy/ingress namespaces (plus
instance namespaces once #186's API keys exist). Defense in depth only:
not every CNI enforces NetworkPolicies, so it is never the only check.

Rejected:

- **Shared secret only:** works with any proxy, but the static value is
  the weakest of the options, so it's the fallback, not the default.
- **NetworkPolicy only (trust the network):** silently insecure on CNIs
  that don't enforce policies, and conflicts with agents calling the
  in-cluster API (#186).
- **JWT only:** excludes header-only proxies.
- **mTLS between proxy and AgentHive:** strong, but few proxies make
  client certificates easy, and it's the most setup for the least common
  case.

### 1.5 Rules for every mode: credentials never reach agent pods (decided)

Found in the code (2026-11-19; fixed independently in #222):
`internal/apiserver/terminal.go`'s
proxy replaces only `Authorization` and forwards everything else to ttyd
inside the agent pod, **including the browser's `Cookie` header**;
`browser.go` replaces `Cookie` but forwards every other header (e.g.
`Cf-Access-Jwt-Assertion`). Harmless without auth. With auth, code
running as root in the agent pod could capture Alice's session cookie
or token from her own terminal traffic and replay it against AgentHive
as Alice, possibly an admin. So:

1. **Every proxy to an instance pod strips the caller's credentials**
   (`Cookie`, `Authorization`, the configured identity and assertion
   headers, `X-AgentHive-Proxy-Auth`) and then sets only what the
   upstream needs (ttyd's Basic auth, webauth's cookie). One shared
   helper, with a test per proxy route.
2. **Auth cookies are host-only** (no `Domain` attribute). Agents'
   public hostnames (`hive-<id>-tty.<domain>`) share the domain, and a
   cookie scoped to `.example.com` would be sent straight to agent pods.
   For `proxy` mode, `docs/security.md` tells admins to keep the proxy's
   own cookie host-only too (oauth2-proxy's `--cookie-domain` unset).
3. **Cookie-authenticated requests are CSRF-safe:** `SameSite=Lax`, and
   mutating API calls require `Content-Type: application/json` (which a
   cross-site form can't send). WebSocket upgrades (terminal, shell,
   edit-session shell, log stream) check `Origin` against AgentHive's
   own host, since browsers attach cookies to cross-site WebSocket
   handshakes.

## 2. Authorization: admin vs. user

### 2.1 Role assignment and enforcement

- **Role assignment:** in `proxy` (and later `oidc`) mode, an IdP group
  mapped to admin (`auth.proxy.adminGroups`), plus a static
  `auth.proxy.adminUsers` list of emails as a bootstrap and break-glass
  option. In `local` mode, `auth.local.adminUsers` (htpasswd has no
  groups). In `none` mode, every caller is admin. Everyone else
  authenticated is a user. Roles are computed per request from the
  current values, not stored, so removing someone from the admin group
  takes effect on their next request.
- **Enforcement:** every route is registered through one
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
- **owner**: the resource's owner, or an admin (section 3.3; admin
  access to another user's sensitive routes is audited).
- **admin**: admins only.
- **user (filtered)**: any user, but the response contains only what they
  may see.

All 64 routes registered in `internal/apiserver/server.go` as of
`dad8876`, plus the four new ones marked "New". Instance routes are shown with `{id}`, the addressing decided
in section 3 (today they take `{name}`):

| Route | Level | Notes |
|---|---|---|
| `GET /healthz` | public | Probes. |
| `POST /api/auth/login` | public | New (section 1.3), `local` mode only. Rate-limited. |
| `POST /api/auth/logout` | public | New. Clears the session cookie. |
| `GET /api/auth/me` | user | New. The caller's identity and role, so the UI can hide admin pages. |
| `GET /api/version` | public | Harmless; the UI shows it. Could be `user`. |
| `GET /` (static UI) | public | The SPA itself; the API calls it makes are what's protected. |
| `GET /api/instances` | user (filtered) | Users see their own instances. Whether they also see others' read-only is open (section 3). Admins see all. `?name=<name>` narrows to the caller's own instance of that name (section 3). |
| `POST /api/instances` | user | Records the caller as owner. Per-user limits (section 4). |
| `POST /api/instances/check` | user | Read-only precheck. Names are per user (section 3), so a name clash is only ever with the caller's own instance. |
| `GET /api/instances/{id}` | owner | |
| `GET /api/instances/{id}/details` | owner | Pods, events and steps for the status panel. |
| `PUT /api/instances/{id}` | owner | Gated fields (section 3.4) refused with `403` for non-admins. Same check on `POST /api/instances`. |
| `PUT /api/instances/{id}/owner` | admin | New (3.2). Owner transfer; moves the name claim. |
| `DELETE /api/instances/{id}` | owner | |
| `POST /api/instances/{id}/restart` | owner | |
| `GET /api/instances/{id}/terminal/` | owner | **Most sensitive**: a live shell into the agent, with its credentials in env. |
| `GET /api/instances/{id}/browser/` | owner | Proxy logs in on the caller's behalf. |
| `GET /api/instances/{id}/password` | owner | Returns Basic-auth passwords. The one deliberate secret read-back. |
| `GET /api/instances/{id}/shell` | owner | `exec` into the pod (root, or the agent UID with `?user=agent`). Same sensitivity as terminal. |
| `GET /api/instances/{id}/logs` | owner | A task's pod log, snapshot or SSE stream. Sensitive: agent output can echo prompts, file contents and tokens. |
| `POST /api/instances/{id}/save-config` | owner | The saved config becomes owned by the caller. |
| `GET /api/saved-configs` | user (filtered) | Saved configs contain logins and session history, so they're personal (section 4.3). Admins see all (3.3). Saved-config routes below move from `{name}` to `{id}`. |
| `DELETE /api/saved-configs/{name}` | owner | Owner of the saved config. |
| `POST /api/saved-configs/{name}/edit-session` | owner | Starts a pod with the tarball unpacked. |
| `DELETE /api/saved-configs/{name}/edit-session` | owner | |
| `GET /api/saved-configs/{name}/edit-session/shell` | owner | **Easy to miss**: another `exec` route, into the config-editor pod. Same sensitivity as the instance shell. |
| `POST /api/saved-configs/{name}/edit-session/save` | owner | |
| `GET /api/credentials` | user (filtered) | Names and kinds only (values are never returned). The caller's personal credentials plus shared ones (section 4.2); admins see all. |
| `POST /api/credentials` | user | Creates a personal credential owned by the caller. `shared: true` is admin-only. |
| `DELETE /api/credentials/{id}` | owner | Personal: owner or admin. Shared: admin. Moves from `{name}` to `{id}` (4.2). |
| `GET /api/custom-skills` | user | Needed by the create dialog. |
| `POST /api/custom-skills` | admin | Global library today. Per-user skills are a possible later extension. |
| `GET /api/custom-skills/{name}` | user | Content isn't secret. |
| `PUT /api/custom-skills/{name}` | admin | Changing a skill marks it outdated on every instance using it, including other users'. |
| `DELETE /api/custom-skills/{name}` | admin | |
| `GET /api/repositories` | user (filtered) | Needed by RepoPicker. Personal plus shared (section 4.3). |
| `POST /api/repositories` | user | Personal, owned by the caller; `shared: true` is admin-only. |
| `PUT /api/repositories/{id}` | owner | Shared: admin. |
| `DELETE /api/repositories/{id}` | owner | Shared: admin. |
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

### 3.2 Ownership and visibility (decided)

**Decision (2026-11-19): users see only their own agents; admins see
everyone's.**

- `spec.owner` on the `AgentInstance` holds the creator's `Subject`
  (section 1.1: stable and mode-prefixed, not the email, which can
  change). The namespace gets the label `agenthive.io/owner=<owner-key>`
  (a short hash; label values can't hold an email or `:`), so admins can
  `kubectl get ns -l agenthive.io/owner=…`.
- `GET /api/instances`, the Agents list and the Hive view all go through
  the same filter. Admins get an owner column and an owner filter.
- Agents created under `auth.mode: none` are owned by the placeholder
  `none:` subject. After switching to `local`/`proxy`, admins see them as
  **unowned** and assign them with an admin-only owner-transfer action
  (`PUT /api/instances/{id}/owner`), which also moves the name claim and
  fails with `409` if the new owner already has that name.

Rejected: **everyone's agents visible read-only.** Good for team
awareness, but it exposes other users' repo URLs, capabilities and
public hostnames, which are guarded only by each agent's own password.
Team-scoped visibility fits better with teams later ("Room for more
roles").

### 3.4 What an owner may set (decided)

**Decision (2026-11-19):**

| | Fields |
|---|---|
| **Owner, freely** | name, agent type, LLM settings and opencode config, repositories and credentials the owner may use (4.2, 4.3), custom skills, restoring a saved config (**the owner's own only**), code-server, browser, opencode terminal, registry, k8s awareness, task mode and instructions, storage sizes, resources (capped later by #187) |
| **Owner, from an admin list** | agent image and tools image (the Harness catalog; no free-text repository/tag), `runtimeClassName` (an admin-set allowed list with a default, so a user can't drop from `kata`/`gvisor` to plain `runc`) |
| **Admin only, unless an admin allows it for users in Settings** | public hostname overrides (`ingressHost`, `codeServerHost`, `browserHost`, `opencodeTerminalHost`; users get the ID-derived defaults), buildkit, the k8s sandbox |
| **Admin only** | storage class (already a Settings value) |

Why the gated ones:

- **Hostname overrides can hijack another user's traffic.** #106 only
  warns on duplicates. Bob setting his `ingressHost` to
  `hive-<alice-id>-tty.example.com`, or to AgentHive's own host, leaves
  it to the ingress controller which backend wins, and Bob's pod can end
  up receiving Alice's requests, Basic-auth login included.
- **Buildkit is privileged.** `buildkitd-deployment.yaml` runs
  `privileged: true`; with `buildkit.multiarch: true` (the default) it
  also sets `hostPID: true` and a privileged `binfmt` init container, and
  the namespace goes to Pod Security level `privileged`. A buildkit
  container escape (the 2024 "Leaky Vessels" CVEs were in this class)
  from one user's build is root on the node, and so access to every
  user's Secrets.
- **The k8s sandbox** gives the agent RBAC in a second namespace; the
  admin's Settings already gate it globally, and this adds the per-role
  gate.
- **Free-text images and runtime classes** don't give a user more power
  in their own pod than a root shell already does, but runtime class is
  the admin's isolation choice, and a curated image list is the admin's
  supply-chain control.

Enforcement: the API refuses a create or update that sets a gated field
to a non-default value for a non-admin (`403`, naming the field), and
the dialog hides or disables those controls. An admin editing a user's
agent can set them.

Follow-ups that would hand gated fields back to users: rootless buildkit
(`moby/buildkit:rootless`, not privileged and no `hostPID`, at the cost
of a relaxed seccomp/AppArmor profile), and hostname overrides refused
(not warned) when they'd duplicate another instance's or AgentHive's own
host.

### 3.3 Admins reach everything, audited (decided)

**Decision (2026-11-19):** admins can do everything an owner can on
every user's agents and saved configs, including the terminal, shell,
browser proxy, password read-back, task logs and saved-config edit
sessions.

- Restricting admins here would be theater: admins set the toolbox,
  runtime and capability images (Harness page), so they can already run
  any code in every user's pod.
- Every access by an admin to **another user's** sensitive route
  (terminal, shell, browser, password, logs, saved-config edit-session
  and shell) is written to the audit log with both identities (section 6).
- The UI shows a banner on those pages: *"You're in Alice's agent."*

Rejected: **lifecycle only** (admins list, restart and delete but can't
open terminals, passwords or config contents). It signals intent but
protects nothing, given image control, and blocks legitimate support.

## 4. Shared resources

### 4.1 "Shared" means "disclosed to whoever attaches it"

Attaching a credential copies its value into the instance's own
ssh/env Secret in `hive-<id>`, and from there into the agent's
environment. The instance's owner has a terminal into that agent:

```sh
alice@agent$ echo $ANTHROPIC_API_KEY   # the admin's key, in plain text
```

So the question in #111 ("can user A attach admin's
`ANTHROPIC_API_KEY` without seeing its value?") has the answer **no**,
for any design where the value reaches a pod the user controls. Values
stay write-only in AgentHive's API and UI (AGENTS.md "Never round-trip
secrets" still holds), but sharing a credential with users is sharing
its value. The only way to keep a master key hidden is a per-user key in
front of it, for example LiteLLM virtual keys per user (out of scope;
a possible follow-up where AgentHive mints them).

### 4.2 Credentials: personal, plus admin-shared (decided)

**Decision (2026-11-19):**

- **Personal credentials:** any user creates their own (a `GH_TOKEN`, an
  SSH deploy key, their own LLM key). Only the owner (and admins, see
  3.3) sees them in `GET /api/credentials` and can attach them.
- **Shared credentials:** an admin marks a credential `shared`. Every
  user can list (name and kind only) and attach it. The share action
  carries a warning: *"Users who attach this credential can read its
  value from their agent."* Only admins create, share, unshare or delete
  shared credentials.
- **Addressing:** credentials get an ID and routes move to
  `/api/credentials/{id}` (breaking, like instances). Names are unique
  per owner; shared credentials are their own group, so Alice's personal
  `GH_TOKEN` and a shared `GH_TOKEN` can coexist and the UI shows which
  is which. Instance specs reference credentials by ID internally.
- **Attach check:** creating or updating an instance with a credential
  the caller may not use (someone else's personal one) is refused with
  the same "unknown credential" error as a dangling reference (#214), so
  it doesn't reveal that the ID exists.
- **Unsharing** doesn't touch instances that already have the value (it's
  in their Secret already); `usedBy` (#213) shows who, and the warning
  says rotating the value is the only real revocation.
- **Upgrade:** credentials that exist when an install switches from
  `none` to `local`/`proxy` become **admin-owned and unshared**, so an
  upgrade can't disclose them to every user. Admins share what they mean
  to share.

Rejected:

- **Personal only:** simplest, nothing disclosed, but every user brings
  their own LLM key and admins can't hand out a team token.
- **Admin-shared only:** users couldn't add their own `GH_TOKEN`, which
  agents that push code need.
- **"Attach without seeing"** via a hidden-value flag: impossible while
  the value lands in the user's own pod (4.1); it would only hide it from
  the UI and give a false sense of protection.

### 4.3 Repositories, saved configs, custom skills

- **Repositories** follow credentials: personal, plus admin-shared
  (already addressed by `{id}`). A repository may only reference a
  credential its owner may use; a shared repository may only reference a
  shared credential, or users attaching it would get a credential that
  isn't theirs to use.
- **Saved configs** are personal only, never shared: they hold the
  agent's login and session history. Routes move to
  `/api/saved-configs/{id}` with names unique per owner. Admins can open
  them (3.3), audited.
- **Custom skills** stay a global library, admin-managed (content isn't
  secret, and changing one marks it outdated on every instance using
  it). Per-user skills are a possible later extension.
- **Limits** (instance count, running tasks, CPU/memory per user): #187,
  on top of the owner model here.

## 5. Kubernetes-side isolation

### 5.1 One cluster identity

AgentHive's ServiceAccount stays the only identity that talks to the
cluster on users' behalf; users never get kube credentials. What that
implies:

- Every authorization decision is AgentHive's (sections 2 and 3);
  Kubernetes RBAC can't help, because every call is made as the same SA.
  A bug in an owner check is a cross-user bug.
- Kubernetes' own audit log shows only AgentHive's SA, so AgentHive's
  audit log (section 6) is the only record of which user asked.
- Agents' own ServiceAccounts are separate: the agent SA has no rights in
  its instance namespace, and the `admin` ClusterRole in its sandbox
  namespace when the k8s sandbox is on.

### 5.2 The k8s sandbox's `admin` role reaches past the sandbox

`agent-sa-admin` binds the `admin` ClusterRole in `hive-<id>-sandbox`
(`internal/instances/namespace.go`). That role can create Ingresses
with **any host** and Services of type `LoadBalancer`/`NodePort`, which
is the hostname hijack from section 3.4 by another route, plus exposure
outside the cluster. Section 3.4 already makes the sandbox admin-only
unless an admin allows it for users. Follow-up: a narrower sandbox role
for users (workloads, ConfigMaps, Secrets, Services of type `ClusterIP`;
no Ingress, no `LoadBalancer`/`NodePort`, no NetworkPolicy changes),
enforced with a ValidatingAdmissionPolicy where RBAC can't express it
(Service type).

### 5.3 Network isolation between users (decided)

Each instance exposes these Services, reachable today from any pod in
the cluster:

| Service | Port | Auth |
|---|---|---|
| main UI / ttyd | 80 | Basic auth (per-instance password) |
| code-server | 80 | password |
| browser | 80 | webauth login |
| opencode terminal | 80 | Basic auth |
| registry | 5000 | **none** |
| buildkitd | 1234 | **none** (and privileged, section 3.4) |

So Bob's agent can push over an image in Alice's registry that her
sandbox deploys from, or run builds on Alice's buildkitd, which pushes
with her registry credentials.

> **Correction (#229):** the table above overstates it. Before #229 the
> registry and buildkitd were already reachable only from their own
> namespace (`allow-registry-from-same-namespace`,
> `allow-buildkitd-from-same-namespace`). The real gaps were the UI
> ports (open to every namespace) and sandbox namespaces (no policy at
> all). The setting is `networkPolicy.ingressFrom` (raw peers), not
> `ingressNamespaces`, and it's opt-in via `networkPolicy.exposedPorts:
> restricted` rather than automatic in `local`/`proxy` mode; on Cilium's
> Gateway an optional `CiliumNetworkPolicy` add-on is needed (see
> `docs/security.md`).

**Decision (2026-11-19): a baseline NetworkPolicy per instance.** When
`auth.mode` is `local` or `proxy`, every instance namespace and its
sandbox namespace get a default policy:

- **Ingress allowed only from** the namespace itself, its sandbox
  namespace (and the reverse), AgentHive's namespace (the terminal,
  browser and edit-session proxies), and the namespaces listed in
  `networkPolicy.ingressNamespaces` (ingress controller / gateway, for
  public hostnames). Everything else, including every other `hive-*`
  namespace, is denied.
- **Egress unrestricted:** agents need the internet and the LLM
  endpoints. Egress restrictions are #100's presets, layered on top.
- Not created under `auth.mode: none` (single user; nothing to isolate
  from), so existing installs see no change until they switch.
- AgentHive's own pod gets the policy from 1.4 when
  `auth.networkPolicy.enabled` is on; instance namespaces must stay
  allowed there once #186's API keys exist.

**Residual risk, accepted:** NetworkPolicies are only enforced by CNIs
that implement them (Calico, Cilium, kube-router, ...; not plain
flannel). On a non-enforcing CNI the policy is silently a no-op, and
the registry and buildkitd stay reachable across users without any
auth. `docs/security.md` and `docs/installation.md` state that
multi-user isolation between agents requires an enforcing CNI, and
recommend leaving buildkit and the registry off for users (3.4) on
clusters that don't have one.

Rejected (for now):

- **NetworkPolicy plus app-level auth on registry and buildkitd**
  (htpasswd with a generated per-instance password; buildkit's native
  mTLS with per-instance certs). Closes the residual risk above, but
  adds certificate and password plumbing to two capabilities. Can be
  added later as its own issue without changing anything here.
- **App-level auth only, no policy:** works on any CNI, but every future
  sidecar needs its own auth, and the password-protected services stay
  reachable by every pod.

## 6. Audit (decided)

**Decision (2026-11-19): structured audit lines on stdout, plus
"last changed" stamps on everything that's stored.**

**Audit lines.** A separate logger writes one JSON line per audited
request, so any log collector (Loki, ELK, `kubectl logs`) picks them up
with no new storage:

```json
{"audit":true,"time":"2026-11-19T18:02:11Z","requestId":"7f3c…",
 "actor":{"subject":"local:alice","email":"","role":"user","via":"local"},
 "action":"PUT /api/instances/{id}",
 "target":{"kind":"instance","id":"k7x2m9pq4rtz","name":"dev","owner":"local:alice"},
 "crossUser":false,"status":200,"client":"10.42.0.17"}
```

- **Audited:** every mutating call (success or failure), every sensitive
  read (terminal, shell, browser, password, logs, saved-config edit
  session and shell), every login attempt (success and failure, username
  only), and every `401`/`403`.
- **`crossUser: true`** when an admin acts on another user's resource
  (section 3.3), so those accesses are easy to filter.
- **Never recorded:** request or response bodies, secret values,
  passwords, tokens, cookies. For settings, the names of the fields that
  changed, not their values.
- Emitted by the same route-registration helper that enforces the access
  level (2.1), so a new route is audited by construction.
- Without a log collector, history only lasts as long as the pod's log;
  `docs/security.md` says so.

**Last-changed stamps.** Every settings key, credential, repository,
saved config and instance records `updatedBy` (subject) and `updatedAt`.
For settings (one ConfigMap today), that's a small metadata map next to
the values. This answers #1's question ("was this deliberately set, and
by whom?") for the current value even without a log collector. It
doesn't replace #1's history/versioning redesign; it gives it the actor.

Rejected:

- **An in-cluster audit store with an admin Activity page, now:**
  useful, but brings retention and etcd-growth decisions into this epic.
  A follow-up on top of the same records (a capped store, or
  `AuditEvent` CRs pruned after N days).
- **Kubernetes Events:** expire after about an hour by default and show
  AgentHive's ServiceAccount as the actor (5.1).

## 7. Survey

How comparable tools do it, and what this design takes from each:

| Tool | Authentication | Roles | Names / ownership | Taken here |
|---|---|---|---|---|
| **JupyterHub** | pluggable `Authenticator` classes (PAM, OAuth, the local `NativeAuthenticator`, a dummy one for dev) in front of one user model | `admin_users` list, or groups; scopes in newer versions | per-user servers, optionally named per user; users see only their own; admin access to users' servers is a setting | the authenticator → identity split (1.1), an admin list as bootstrap, users see only their own |
| **Argo CD** | local accounts (bcrypt in `argocd-secret`), SSO via Dex/OIDC | Casbin policy CSV; IdP groups mapped to roles (`g, my-org:team, role:admin`) | apps in projects | the generated `argocd-initial-admin-secret` pattern (1.3), IdP group → admin (2.1), room for policy-based roles later |
| **Coder** | built-in password, OIDC, GitHub | owner, user-admin, template-admin, auditor, member | workspaces named per user (`owner/workspace`); admins publish templates | per-user names (3.1), admin-curated templates/images (3.4, #105) |
| **Backstage** | auth providers plus "sign-in resolvers" that map an IdP identity to a User entity; a guest provider for dev | permission framework with policies | catalog entities with an owner | user records keyed by a resolved identity (1.1), `none` as the dev/guest mode |
| **Gitpod (Ona)** | SSO via OIDC per organization | organization owner / member | workspaces addressed by ID | ID-addressed resources (3.1) |

Common to all of them: one internal identity regardless of how the user
logged in, a small fixed set of roles to start with, an explicit
bootstrap admin, and per-user ownership as the default visibility.

## 8. Where the new state lives (decided)

**Decision (2026-11-19): stay in-cluster; no database.** The operator
note's [Decision 1](operator.md#decision-1-no-external-database) holds
for multi-user. Everything this design adds is small and fits the
existing pattern:

| New state | Where | Notes |
|---|---|---|
| User records (1.1) | one small object per user in AgentHive's namespace, named by owner key | Tens to hundreds. A CR (`HiveUser`) if the typed-records direction from `operator.md` phase 4 is taken by then, otherwise a labelled ConfigMap. |
| Local passwords, session signing key (1.3) | Secrets | |
| Ownership (3.2) | `spec.owner` on the `AgentInstance`, plus the `agenthive.io/owner` label | Label-selected `List` from the informer cache. |
| Per-owner name uniqueness (3.1) | name-claim ConfigMaps `agenthive-name-<owner-key>-<name>` | The #110 mechanism, keyed by owner. |
| Credential owner, shared flag, ID (4.2) | labels and annotations on the existing credential Secrets | |
| Saved-config owner (4.3) | metadata next to the tarball on the saved-configs PVC | |
| `updatedBy`/`updatedAt` (6) | annotations; for settings, a metadata map next to the values | |
| API keys (#186) | one Secret per key, named by key ID (`ahk_<id>_<secret>`), holding a hash | A lookup is one `Get`, not a scan. |
| Per-user quotas (#187) | counted from the informer cache | The race between two concurrent creates needs a per-owner serialization point (a claim-like object, or optimistic concurrency on a per-owner counter). The most awkward piece without a database, but solvable. |
| Audit (6) | stdout | |

Why not a database now:

- **The real state stays in the cluster anyway:** namespaces, pods,
  PVCs, the Secrets copied into `hive-<id>`, and the `AgentInstance` CRs
  the controller reconciles. A database would be a second source of
  truth, and every owner check would span both ("Alice owns X" in the
  database, X itself a CR).
- **Transactions wouldn't cover the multi-object operations either.**
  Owner transfer and credential sharing touch cluster objects (claims,
  Secrets in instance namespaces), so they need careful ordering with or
  without a database. The claim pattern handles them within the cluster.
- **Operational cost:** Postgres is another thing to run, back up,
  upgrade and make highly available; SQLite would sit on AgentHive's RWO
  PVC, pinning it to one pod and working against the leader-elected
  controller (#140).

When a database would earn its place: an audit history browsable in the
UI with retention; per-user usage or cost metering (high write volume,
time-series queries); settings version history beyond what CR
generations and audit lines give (#1); thousands of users or instances.
Even then, the first step is an **append-only store for events and
metrics next to the cluster**, with configuration and instance state
staying in it.

## Follow-up implementation issues

Created 2026-11-19, in order; each depends on the ones it names.
Breaking ones are marked **(!)**; their PRs get `!` in the title and an
`## Upgrade notes` section.

| Issue | Scope | Depends on | Sections |
|---|---|---|---|
| #222 | `fix:` strip caller credentials in the proxies to agent pods (already open; independent) | — | 1.5 |
| #223 | **Auth foundation (!)**: `Identity`, the authenticator chain, `auth.mode` required (`none` only at first), the route-registration helper with a required level per route plus a test that walks the mux, `GET /api/auth/me`, audit lines and `updatedBy`/`updatedAt` stamps | — | 1.1, 1.2, 2.1, 6 |
| #224 | **`local` mode**: htpasswd Secret watch, initial admin, login/logout, signed session cookie, rate limiting, CSRF and WebSocket `Origin` checks, the UI login page | #223 | 1.3, 1.5 |
| #225 | **`proxy` mode**: `jwt` and `sharedSecret` trust, `adminGroups`/`adminUsers`, the optional NetworkPolicy on AgentHive's pod | #223 | 1.4 |
| #226 | **Ownership and `{id}` routes (!)**: `spec.owner`, the owner label, per-owner name claims, `{id}` routes with the one-release `{name}` alias and `?name=`, owner checks on every owner route, list filtering, owner transfer, the UI switched to IDs, the cross-user banner | #223 | 2.2, 3.1–3.3 |
| #227 | **Personal and shared resources (!)**: credentials and saved configs on `{id}`, personal + shared credentials and repositories, the attach check, the upgrade step that makes existing credentials admin-owned and unshared | #226 | 4.2, 4.3 |
| #228 | **Owner-settable field gating**: Settings toggles allowing users hostname overrides, buildkit and the k8s sandbox; images from the catalog only; a runtime-class allowlist; `403` naming the field | #223, #226 | 3.4 |
| #229 | **Baseline NetworkPolicy per instance namespace** in `local`/`proxy` mode, coordinated with #100 | #223 | 5.3 |
| #230 | **Role-aware UI**: hide admin pages for users, the owner column and filter for admins | #223, #226 | 2.1, 3.2 |
| #231 | **Docs** (`documentation`): `security.md` (modes, trust, CNI requirement, cookie scoping), `installation.md`, `agentic-install.md`, `agentic-upgrade.md`, `api.md` (`{id}` routes, auth routes), `ui-guide.md` | #224–#230 | all |

Later, each its own issue when wanted: built-in `oidc` mode (reuses the
`jwt` verifier); a Users page for `local` mode; rootless buildkit; a
narrower sandbox role for users (5.2); refusing duplicate hostnames for
non-admins; app-level auth on registry and buildkit (5.3); an audit
Activity page; per-user LiteLLM virtual keys (4.1). Already open and
depending on this epic: #186 (scoped API keys for agents, an
authenticator in 1.1) and #187 (per-user quotas, on the owner model).

## Breaking changes

All of these land with the follow-up issues above, not in one release
necessarily; each PR's `## Upgrade notes` carries its own.

- **`auth.mode` must be set** (section 1.2, #223). An upgrade without
  it fails at render time, changing nothing. Set `auth.mode: none` to
  keep today's behavior.
- **Instance routes move from `{name}` to `{id}`** (section 3.1, #226).
  API clients that build `/api/instances/<name>/...` paths must switch to
  the `id` from `GET /api/instances` (or `?name=`). `{name}` keeps working
  for one release with a `Deprecation` header. Copied Terminal links from
  before the upgrade stop working once the alias is removed.
- **Credential and saved-config routes move from `{name}` to `{id}`**
  (sections 4.2, 4.3, #227), with the same one-release `{name}` alias.
- **Existing credentials become admin-owned and unshared** when an
  install leaves `auth.mode: none` (4.2, #227): users don't see them
  until an admin shares them.
- **Non-admins can no longer set** hostname overrides, buildkit, the k8s
  sandbox, free-text images or arbitrary runtime classes (3.4, #228),
  unless an admin allows them. Only matters once an install has users;
  in `none` mode everyone is admin.
- **Instance namespaces get a NetworkPolicy** in `local`/`proxy` mode
  (5.3, #229). Anything that reached an agent's services from another
  namespace (other than AgentHive's and `networkPolicy.ingressNamespaces`)
  stops working.

Not breaking: nothing changes for an install that sets `auth.mode: none`
beyond the `{id}` routes and the one-time value.

## Room for more roles

The design keeps two roles but avoids closing doors:

- **Roles are computed per request** from the `Identity` (2.1), not
  stored on users, so a policy file (Argo CD-style `role, resource,
  action`) can replace the two-role check later without migrating data.
- **The route helper takes a level, not a role name** (`public`, `user`,
  `owner`, `admin`), so a new role is a new mapping from levels to
  identities, plus finer levels where needed (e.g. a read-only
  `auditor` that gets `GET` on admin routes).
- **Teams:** `spec.owner` is a subject today. A team becomes either a
  second field (`spec.team`) used by the visibility filter (3.2) and the
  shared-credential scope (4.2: "shared with team X" instead of "shared
  with everyone"), or a group-shaped owner (`group:eng`). Names would
  then be unique per owner, team included; the per-owner claim (3.1)
  already supports that.
- **Scoped non-human callers** (#186's API keys) are just another
  authenticator whose `Identity` carries the owner and a scope that the
  route helper checks alongside the level.
