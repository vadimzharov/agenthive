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
  terminal proxy forwards the browser's `Cookie` header today.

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

Found in the code (2026-11-19): `internal/apiserver/terminal.go`'s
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
  matters for the proxy-header trust model (section 1.4).

## 6. Audit

TODO: log the acting user on every mutating call (relates to #1).

## 7. Survey

TODO: Coder, Gitpod/Ona, JupyterHub, Backstage, Argo CD RBAC.

## Follow-up implementation issues

TODO, once the open decisions above are settled.

## Breaking changes

TODO. Known so far:

- **`auth.mode` must be set** (section 1.2). An upgrade without it fails at
  render time, changing nothing. Set `auth.mode: none` to keep today's
  behavior.
- **Instance routes move from `{name}` to `{id}`** (section 3.1). API
  clients that build `/api/instances/<name>/...` paths must switch to the
  `id` from `GET /api/instances` (or `?name=`). `{name}` keeps working
  for one release with a `Deprecation` header. Copied Terminal links from
  before the upgrade stop working once the alias is removed.

## Room for more roles

TODO.
