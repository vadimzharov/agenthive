# Security reference

The detailed security behavior of AgentHive, for admins and auditors: how
sign-in and access control work, what isolates agents, what every component
runs with, what AgentHive itself is allowed to do, and what it records. For
the overview, read the [security model](../concepts/security-model.md)
first.

## Registry pull credentials {#registry-pull-credentials}

Use a registry account that can only pull images, such as a Harbor robot
account with pull permission. Never use the account that pushes images.
AgentHive copies the registry credential into every agent namespace that runs
the image, including build and extension namespaces. The agent can read the
Kubernetes Secret there, so the credential must not grant push access.

## Chat service

The optional chat service is disabled by default. When enabled, it runs as one non-root pod with a read-only root filesystem, no Kubernetes service account token, and no Kubernetes API rights. Its NetworkPolicy permits ingress only from AgentHive on port 8443 and egress only for DNS and HTTPS outside private IPv4 ranges. AgentHive creates a private CA, service certificate, and bearer secret in the `agenthive-chat` Kubernetes Secret, then reads it through the Kubernetes API. It stores the Telegram bot token separately in the `agenthive-chat-telegram` Kubernetes Secret; only the chat service mounts that token. The token is never returned by an API response or written to logs. A linked Telegram account can answer questions belonging to that AgentHive user and start conversations with that user's agents that have Chat; messages from unlinked accounts and groups are ignored. Whoever controls the linked Telegram account can therefore give these agents work, with all of the agents' tools and credentials. The generated connection Secret is recreated after a restore, while the SQLite question history and account links remain on the chat service's persistent volume.

**What a message in Chat can do.** It starts a run with everything the agent
has: its tools, credentials and network access, without permission prompts,
like a task. Only the owner of the agent can write to it, also when somebody
else is an admin. Owners see their own conversations; admins can read all of
them, and AgentHive audits when they open another user's. API keys of agents
can't use conversations, and read-only API keys can only list and read them.

The audit log has who wrote, to which agent and in which conversation, but never
the text. The chat service stores the messages, the replies and the last 64 KiB
of each run's output. Until it has them, they're in a ConfigMap in AgentHive's
namespace.

## Sign-in and sessions

`auth.mode` is required, and the chart refuses to render without it. In
`none` mode whoever can reach the UI or API has full admin access. Setting
it up is covered in [Sign-in setup](../admin/sign-in.md).

### Local accounts {#local-accounts}

Local accounts can run alone with `auth.mode=local`, or alongside OIDC when
`auth.mode=oidc` and `auth.local.enabled=true`. In the combined setup, each
session is bound to the method that issued it: local sessions use the local
users Secret and OIDC sessions use the identity provider. Disabling local
accounts invalidates local sessions and API keys while leaving OIDC access
available.

## Agent backups {#agent-backups}

An agent backup contains the agent's settings and volume files, including the
code-server data volume when that capability is enabled. The agent's Data
volume also holds any folders selected in **Folders to keep**, including
`~/.config` and `~/.local` when selected. Those folders can contain CLI logins
and other sensitive state, and are included in the encrypted backup. They are
not included in saved configs, which archive only the agent's configured
config directory. The code-server volume stores
the IDE user's home: git logins, tokens, SSH keys, sessions, extensions and
other files saved in the IDE can therefore be included in the backup. Those
files can hold logins, sessions, and tokens the agent saved. The backup file is
always encrypted with age using scrypt and the user's passphrase. Credential
references contain IDs and names only; credential values are not included.

Anyone with the backup file and passphrase can read the agent's saved data.
Administrators can read any agent's volumes through a backup, so treat backup
files and passphrases as sensitive. The download uses a one-time link. The
helper pod transfers volume data using the controls described in
[Agent backup transfers](security.md#agent-backup-transfers).

## Control-plane backups {#control-plane-backups}

The `agenthive backup` command can include credential values, local password
hashes, personal API key digests and webhook signing values when run with
`--include-secret-values`. This is an explicit exception to AgentHive's
write-only handling of those values. Every archive is encrypted with the
passphrase supplied through `--passphrase-file`; AgentHive does not store the
passphrase. Anyone who can read both the archive and its passphrase can
decrypt those values. Keep the passphrase separately from the backup file and
limit access to both.

The Settings page lets an administrator download a one-time encrypted
backup. It can include credential values, local password hashes, personal API
key digests and webhook signing values. API keys cannot create or download a
backup; a signed-in administrator can. The passphrase stays in memory for up
to 60 seconds and is removed when the download link is used or expires. A UI
request to include secret values is refused (`400`) when `auth.mode` is `none`
or `backup.ui.secretValues` is `false`; the chart value defaults to `true`.
Set `backup.ui.secretValues: false` when administrators must not be able to
decrypt users' credentials from a web backup; the command-line backup is
unaffected. See [Back up and restore](../admin/backup-and-restore.md) for
recovery steps and what each option contains.

The command runs with Kubernetes permissions from its kubeconfig or service
account. The optional `backup.serviceAccount.create` chart value creates a
dedicated account that can list and read AgentHive's records, Kubernetes
ConfigMaps, Kubernetes Secrets and the Kubernetes Deployment in the AgentHive
namespace. That account can read Secret values directly through the Kubernetes
API, so give it only to the scheduled backup job and do not reuse it for the
upload or copy container.

**Local sign-in is a separate security boundary.** Local accounts bypass the
identity provider's multi-factor authentication, offboarding and allowed
groups or email domains. Limit and monitor local accounts accordingly; do
not treat OIDC access restrictions as applying to them.

- **Local accounts (`auth.mode=local` or OIDC with local accounts enabled).** Users are stored in a Kubernetes
    Secret in htpasswd format (bcrypt only; non-bcrypt hashes are rejected
    at load time). The session cookie (`agenthive-session`) is signed with
    HMAC-SHA256, marked `HttpOnly`, `Secure`, and `SameSite=Lax`, and
    contains a SHA-256 fingerprint of the user's bcrypt hash. Changing a
    user's password in the Secret invalidates all existing sessions for
    that user within seconds (the Secret is watched, not polled). The
    cookie is valid for 12 hours.
- **Local auth rate limits.** Failed login attempts are limited per
    (username, IP) to 10 per minute and per username (across all IPs) to
    30 per minute. The client IP is extracted without the ephemeral port
    so requests from the same IP share a window. Behind an Ingress the
    per-IP limit is effectively per-ingress-load-balancer, and a flood
    targeting one username can delay that user's login for up to a minute.
    Rate-limited attempts return `429` with a `Retry-After` header.
    Rate-limiter memory is bounded: entries with expired windows are
    cleaned up, and the total number of tracked keys is capped at 10,000.
- **Local auth CSRF protection.** Every mutating API route (POST/PUT/PATCH/
    DELETE) that carries a body or a `Content-Type` header requires
    `Content-Type: application/json`; requests with a different content
    type (e.g. `multipart/form-data` from a cross-site form) receive `415`.
    Requests with no body and no `Content-Type` header pass through (e.g.
    `curl -X DELETE` without `-H`). The WebSocket upgrade for the shell
    uses gorilla/websocket's default Origin check, which rejects cross-origin
    connections.
- **Local auth audit.** Login and logout produce audit lines. Successful
    login records the actor as `local:<username>`. Failed login and
    rate-limited attempts record the target as `{"kind":"user","name":"<username>"}`
    with an empty actor and the appropriate status (`401` or `429`). The
    password never appears in audit output or in the `log` stream.
- **OIDC auth audit.** Successful callback sign-in and OIDC logout produce
  audit lines with the resolved identity (`via: oidc`). Callback failures
  record the `signin_error` reason code, such as `expired`, `provider_error`,
  or `not_allowed`; the provider's error details are kept out of the audit
  record. Authorization codes, state, nonce, ID tokens, and cookies are
  never recorded.
- **Local auth requires HTTPS** (or `kubectl port-forward` to `localhost`).
    The session cookie is marked `Secure`, so it will not be sent over
    plain HTTP. Without HTTPS the cookie is never delivered and login
    will fail.

### Proxy mode

- **Proxy mode (`auth.mode=proxy`).** AgentHive trusts an authenticating
    proxy (oauth2-proxy, Pomerium, Cloudflare Access, etc.) sitting in
    front of it. Two trust modes are supported:

    - **`trust: jwt` (recommended).** The proxy forwards a signed JWT
      (e.g. `Authorization: Bearer <id_token>`). AgentHive verifies the
      signature against the IdP's JWKS (fetched via OIDC discovery from
      `auth.proxy.jwt.issuerURL`, or from an explicit
      `auth.proxy.jwt.jwksURL` for providers without discovery like
      Cloudflare Access and Pomerium). Only RS*, ES*, and PS* algorithms
      are accepted; `none` and all HMAC variants are rejected. The `iss`,
      `aud`, and `exp` claims are validated. Nested claim paths
      (e.g. `realm_access.roles`) are supported via dotted notation in
      `auth.proxy.jwt.claims.*`.

    - **`trust: sharedSecret` (fallback).** The proxy injects a shared
      secret in `X-AgentHive-Proxy-Auth` (constant-time compared against
      the value in the configured Kubernetes Secret). Identity headers
      (`Remote-User`, `Remote-Email`, `Remote-Groups`, configurable) are
      only read when the secret matches. Weaker than JWT mode: one static
      value, which leaks if anything logs request headers.

    Roles are computed per request from `auth.adminGroups` (group
    membership) and `auth.adminUsers` (email or username match,
    case-insensitive). In proxy mode, identity values are trusted as
    provided by the authenticating proxy. The legacy keys `auth.proxy.adminGroups`
    and `auth.proxy.adminUsers` still work: a non-empty legacy list takes
    precedence over its top-level counterpart; otherwise the top-level list
    is used.
    Both empty is a startup failure. The shared secret
    is read once at startup (restart on rotation).

    **Proxy configuration:** The proxy must skip authentication for the
    tokenized terminal/browser paths so sandboxed iframe requests are not
    blocked. For oauth2-proxy:
    `--skip-auth-route=GET=^/api/instances/[^/]+/(terminal|browser)/t/`.
    For Pomerium: a separate route with `allow_public_unauthenticated_access: true` on the
    tokenized paths (see Pomerium docs on "allow_public_unauthenticated_access"). For Cloudflare Access: a Bypass policy on a path-scoped application
    (see Cloudflare Access docs on "Bypasses").

    **Token lifetime:** In proxy mode, terminal/browser path tokens carry
    the caller's role and have a 1 h lifetime (vs 12 h in other modes),
    so role changes take effect within 1 h. The UI re-mints tokens on
    every tab open, so this is invisible.

    **Tab tokens and open connections:** Each terminal or browser tab token
    is bound to that part of that agent. A token from one tab cannot be used
    for the other. AgentHive checks access again every 60 seconds while a
    terminal or browser WebSocket is open. Removing the user, removing their
    access to the agent, or deleting the agent closes the connection. Three
    consecutive timed lookup failures also close it; a successful check
    resets the failure count.

    **No logout button:** In proxy mode the proxy owns the session.
    `GET /api/auth/me` shows the user's email or name. A `401` in the SPA
    shows "Session expired — reload the page" (the proxy will redirect to
    the IdP on reload). This needs the proxy to answer unauthenticated
    API calls with `401`, not a redirect to the IdP: a cross-origin
    redirect makes the browser's `fetch` fail outright, and the UI then
    shows "Failed to fetch" instead. For oauth2-proxy set
    `--api-route=^/api/`; it redirects only page loads. Also set
    `--cookie-refresh` shorter than the IdP's ID-token lifetime (often
    1 h), since oauth2-proxy forwards the ID token and AgentHive rejects
    it once it expires.

    **NetworkPolicy (optional):** Setting `auth.networkPolicy.enabled: true`
    is supported only with `auth.mode: proxy`; the chart rejects it in
    `local` or `none` mode. It creates a NetworkPolicy on AgentHive's pod,
    allowing ingress only from
    the peers listed in `auth.networkPolicy.from` (each entry is a standard
    NetworkPolicy peer; a `namespaceSelector` and `podSelector` in the
    same entry mean "these pods in those namespaces"). Rendering fails if
    `from` is empty, since that would deny all ingress. Agent pods can no
    longer reach AgentHive's Service, and neither can any other in-cluster
    API client outside an allowed peer.
    - **Kubelet probes:** they come from the node. Cilium and Calico allow
      node-to-pod traffic by default, so probes keep passing (checked
      with Cilium). Check your CNI if it filters host traffic.
    - **hostNetwork ingress:** if your ingress or Gateway proxy runs with
      `hostNetwork` (e.g. Cilium's Gateway API envoy), no standard
      NetworkPolicy peer selects it, so the policy would block it. Allow
      the authenticating proxy's own pods instead (oauth2-proxy as the
      upstream), or leave this off.
    - Defense in depth only: not every CNI enforces NetworkPolicies.
- **Keep your proxy's cookie host-only.** If you put an authenticating proxy
  (oauth2-proxy, Cloudflare Access, etc.) in front of AgentHive, set its
  cookie with no `Domain` attribute (e.g. oauth2-proxy `--cookie-domain`
  unset). Agent instance public hostnames (`hive-<id>-tty.<domain>`) share
  the parent domain, and a cookie scoped to `.example.com` would be sent
  directly to agent pods, bypassing AgentHive's proxy entirely.

### OIDC mode

- **OIDC mode (`auth.mode=oidc`).** AgentHive runs the OpenID Connect
  authorization-code flow with PKCE. `state` and `nonce` are kept in a
  short-lived signed cookie (10-minute expiry, path-scoped to the callback
  route) and verified in constant time on callback. The PKCE code verifier
  follows the same pattern. The ID token is verified against the issuer's
  JWKS: only RS*, ES*, and PS* algorithms are accepted; `none` and HMAC
  variants are rejected. The `iss`, `aud`, `exp`, and `nonce` claims are
  validated.

  The client secret is stored in a Kubernetes Secret and mounted as a
  read-only file (`AGENTHIVE_OIDC_CLIENT_SECRET_FILE`); it is never exposed
  as an environment variable or logged. OIDC discovery runs in the background
  with capped exponential backoff on startup; until it succeeds, the sign-in
  page says the identity provider can't be reached. Existing sessions, API
  keys, and running agents are unaffected.

  After a successful sign-in, the browser also receives an
  `agenthive-oidc-idt` cookie containing the ID token. It is `HttpOnly` and
  `Secure`, and is scoped to `/api/auth/logout`. AgentHive skips this cookie
  when the token is larger than 3500 bytes. On logout, AgentHive clears the
  cookie and, when present, sends its value to the identity provider as
  `id_token_hint`.

  Admin email matching requires `email_verified: true` in the ID token;
  matching the user's subject remains available without that claim. If the
  provider omits `email_verified`, use the subject in `auth.adminUsers` or
  assign administrators through `auth.adminGroups`. API keys record whether
  the owner's email was verified when they were created, so older keys
  without that marker do not gain admin access through email matching.

  Access control uses `auth.oidc.allowedGroups` and/or
  `auth.oidc.allowedEmailDomains` to restrict who may sign in. Email-domain
  matching requires `email_verified: true` in the ID token; missing or false
  values are rejected. Callback refusals are logged (with the reason, subject,
  and provider error code) without exposing tokens, codes, or the client
  secret.

  AgentHive's session cookie (`agenthive-session`) is signed with
  HMAC-SHA256, marked `HttpOnly`, `Secure`, and `SameSite=Lax`, and lasts
  for the configured `sessionTTL` (12 hours by default). There are no
  refresh tokens.

### AgentHive sign-in on agent URLs

Terminal, Browser, and declared capability URLs can use AgentHive sign-in. Their hostnames route
through the dedicated listener, which checks the user's access on each
request and forwards the capability's generated password. Each hostname receives a
host-only `__Host-agenthive-surface` cookie; the main session cookie is never
shared with agent hostnames. Cookies and caller credentials are removed
before forwarding. Missing or invalid sessions are redirected to the main
AgentHive sign-in flow for page loads; WebSocket and non-GET requests require
a valid session and matching `Origin`.

The code-server IDE uses its own password gate behind this listener. AgentHive
sign-in is enabled only for the AgentHive code-server image v0.1.3 or later;
custom images keep code-server's password login. The gate removes the
authorization header before forwarding to code-server and marks its responses
so AgentHive can reject images without the gate.

Sessions last one hour. Signing out on the main URL does not revoke an
already issued agent-host session immediately; access ends within an hour.
Open responses and WebSockets are rechecked every minute and end within 12 hours.
Restarting
AgentHive closes open connections.

### API keys {#api-key-threat-model}

API keys provide a token-based authentication alternative to session
cookies, useful for CI/CD pipelines, scripted automation, and any client
that cannot maintain a browser session.

**Format and storage.** Keys use the format
`ahk_<id>_<secret>` where the id is a 96-bit lowercase hex value and the
secret is a 256-bit base64url-encoded value. Only the SHA-256 digest is
stored, in a per-key Secret named `agenthive-key-<id>` in AgentHive's
namespace. The raw key value is never stored.

**Shown once.** The bearer token appears only in the `201` Create
response. List, Get, and Revoke endpoints never return the key value.
Authentication uses constant-time digest comparison.

**Expiry and cleanup.** Expiry is mandatory: the default is 30 days and the
maximum is 90 days unless an admin changes them. Any signed-in user can read
the current values with `GET /api/settings/api-key-expiry`; only admins can
change them with `PUT`. Keys that have been expired for more than 7 days are
automatically cleaned up.

**Quota.** Each user is limited to 10 active keys.

**`lastUsed` cadence.** The `lastUsedAt` timestamp is written at most
once per hour to avoid excessive writes, so it is approximate and cannot
serve as an exact audit trail. For precise usage tracking, use the audit
log.

**Revocation.** `DELETE /api/auth/keys/{id}` revokes a key. Only
non-key identities (session or proxy auth) can revoke keys, preventing a
key from revoking itself. Non-admin users can only revoke their own keys.

**Scopes.** Two scopes are supported:
- **`full`** — the key has the same rights as the owning identity.
- **`read-only`** — the key can only make GET requests to an explicitly
  allowlisted set of routes (instances, credentials, repositories, saved
  configs, custom skills, agent defaults, runtime classes, and select
  settings endpoints). Sensitive settings (e.g. k8s-sandbox
  configuration) are excluded even from `read-only` keys.

**Auth mode binding.** A key only authenticates when its owner's subject
belongs to the current identity namespace (`local:` in local mode,
`header:` in proxy sharedSecret mode, `jwt:<issuer>#…` in proxy JWT
mode). Switching `auth.mode`, changing the proxy `trust` setting, or
changing the JWT issuer causes all keys to become `inactive` — they
return 401 on use and appear as `status: "inactive"` in the list.

**Proxy mode gap.** AgentHive has no user directory in proxy mode. A
user removed from the IdP retains working keys until they expire or are
explicitly revoked.

**Auth chain.** The `APIKeyAuthenticator` is first in the authentication
chain. A non-`ahk_` bearer token falls through to session or proxy auth.
An invalid `ahk_` token is terminal — there is no fallback. If the key's
owner no longer exists, authentication fails with 401.

**None mode.** API keys are disabled when `auth.mode=none`; key
endpoints return 404.

### The `ah` CLI {#ah-cli}

The `ah` CLI is a convenience client for the AgentHive API. **It is not a
security boundary:** the key's scope is enforced by the server. The CLI
never checks permissions itself: it only formats output and sends the
key.

In agent pods with the AgentHive access capability, the key is stored as a
read-only file at `/etc/agenthive/access/api-key`. The `ah` CLI reads this
file automatically when no `--key-file` is given.

AgentHive serves `ah` builds at `GET /downloads/ah/{platform}` and
`GET /downloads/ah/SHA256SUMS`. These routes are unauthenticated and serve
only public builds of the same version as the server. In `auth.mode: proxy`,
the authenticating proxy must let these routes through (e.g.
oauth2-proxy `--skip-auth-route=GET=^/downloads/ah/`).

### Instance keys and child agents {#instance-api-keys}

Agent quotas are enforced server-side on every create path, including API,
template, child-agent and webhook creates; client-side usage displays are
informational. Enforcement uses a per-replica in-process lock, consistent
with AgentHive's single-replica deployment.

The **AgentHive access** capability issues an instance key to an agent that
can create child agents. The key uses the `instance` scope: it can read the
issuing agent and manage only its direct children, including creating them,
running and following their tasks, and deleting them. It cannot read or
change the parent, siblings, or unrelated agents, or use personal-key
lifecycle routes. AgentHive creates children with the same owner as the
parent and records the parent relationship. A child cannot enable the
capability, so the hierarchy has one child level.

The key has no expiry. Disabling the last capability that uses it or deleting
the agent revokes it; removing AgentHive access while Chat remains enabled
keeps the key. Owners can rotate it through the AgentHive access panel on the
agent page. Rotation restarts the workload. The key is written to the Secret `agenthive-access` in the agent's own
namespace for the agent to use, and its value
is never returned to the UI or API caller. Metadata contains only the key
ID, issue time, and approximate last-use time. See the [API key guide](../api/guides/conventions.md#instance-scoped-api-keys).

An agent with **Chat** but without **AgentHive access** uses the same key and
CLI, scoped to creating its own questions and taking answers for them. It can
also use `GET /api/version` and `GET /api/auth/me`. It cannot create or manage
child agents, read other agents, or use the key or credential management
routes. Enabling AgentHive access adds its child-agent permissions to that
same key; removing Chat keeps the key while AgentHive access remains enabled.

**Indirect credential reach.** An orchestrator can attach resources
available to its owner to children: credentials, repositories, custom
skills, and saved configs. Saved configs can contain CLI logins. A child
can use what it receives and can consume compute. This means the capability
can extend an owner's access indirectly even though the key itself is
children-only. Give the orchestrator only the permissions and credentials it
needs, set a modest child limit, and treat its output as sensitive.

The key can also report the end of a run on its own agent. The report only
requests an early check and cannot mark a run successful, failed, or cancelled;
AgentHive verifies process state in the agent pod before saving a result.
Reports for another agent's run, a child run, or a run that is no longer active
return the same `404` response as an unknown run.

An instance-scoped key's `GET /api/credentials` list uses regular-user
visibility, even when the instance owner is an admin: the owner's credentials
and shared credentials are listed, while other users' personal credentials
are omitted. An admin-owned instance key can still attach credentials allowed
to its admin owner when creating a child; `?attachable=true` reflects that
attachment access. Scripts that relied on the plain list exposing other users'
credentials should use the attachable list only when they need child-creation
choices.

**Template-limited orchestrators.** Owners can restrict an orchestrator to
selected templates. In that mode the instance key can create only from those
templates, can read only those templates, and cannot list credentials,
repositories, custom skills, or saved configs. The template is revalidated
against the deploying owner's access at creation time.

Children inherit their parent's owner and are deleted with it. The delete
preflight refuses to cascade when any child has deletion protection enabled
(409); remove that protection or delete the children first. Finished task
children are deleted after `finishedChildTTL` (24 hours by default).

**Network path.** Agents reach the control plane over its internal HTTPS
listener, using `AGENTHIVE_URL` and the CA file at `AGENTHIVE_CA_FILE`.
When the proxy-only `auth.networkPolicy` is enabled, the policy admits
AgentHive access and Chat agents on port 8443 through their marked namespaces in
addition to the configured proxy peers; arbitrary agents remain blocked.

## Helper questions {#helper-questions}

[Ask helper](../use/ask-helper.md) sends questions to one persistent agent that an
admin chose.

**Questions are shared data.** They run as tasks in the helper's workspace. Its
owner and the admins can read questions and answers there. Other users can't: a
question that belongs to someone else answers `404`, like an unknown ID. The
audit log records the caller, the page and the result, not the text.

**What is sent:** the question, the page, the user's role, the AgentHive version,
the documentation page and these values. The helper also receives the bounded
built-in page index: titles, short descriptions and Markdown paths. On the
Harness capability detail, a built-in capability's documentation path is sent
when the catalog provides one.

| Page | Values |
|---|---|
| Agents, Templates, Repositories, Saved configs, Webhooks, API keys, Credentials lists | Record counts and a safe message on screen; no record names or values |
| New, edit and template dialogs | Agent type, mode, steps that need attention, the message on screen, and the choices of the current step: names of capabilities and presets, sizes, counts, and whether a key is attached |
| Images page header | Open tab, recipe and build counts, and a safe message on screen |
| Images recipe editor or failed build | Recipe name, Dockerfile (can be turned off), build error |
| Harness | Open tab; for a capability its name, origin, status, number of agents, and its on/off, choice and size settings |
| Credentials form | Kind, new or edit, the message on screen |
| Network | Ingress and egress mode, number of ingress peers, Cilium found, sign-in off, preset names and Attach modes, the message on screen |
| Egress preset editor | Name, Attach mode, rules and host names (can be turned off), the message on screen |
| Settings | Open group |
| Agent that failed to start | Agent type, mode, phase, failed step, error, hint, and log lines only if the user turns them on |
| Agent page | Agent type, mode, state, open tab, enabled capability IDs, child status, whether Edit is available, and restore-hold status; Network mode and effective preset names are loaded when the panel opens |

**What isn't sent:** list-page record names, repository URLs, hostnames, key
names or values, webhook signing secrets, credentials, tokens, environment
values, `opencode.json`, task instructions, and repository settings. Messages
in page lists are filtered to omit URLs, hostnames and text that looks like a
secret. Some errors in dialogs can contain an address. A Dockerfile, a preset's
rules and opted-in log lines are sent as entered, so they can contain a secret
that someone put there. The server also refuses value names that look like a
secret, and more than 8 KiB of values. For an agent page, each field is checked
against its closed value list or an identifier limit. Agent types, capability
IDs and preset names can be created by an admin; they are untrusted text in
the prompt.

**What the helper can do:** it can't have AgentHive access or a Kubernetes
sandbox, must be persistent and must have the AgentHive docs capability. This is
checked for every question. It still has the network access and credentials you
gave it, so attach only its model key.

**Who can ask:** every signed-in user in the browser. API keys and agent tokens
are refused.

**Answers** are shown as Markdown without HTML and images. Only links to the
built-in documentation are clickable.

## Agent-host listener

The `agenthive-surfaces` Service exposes the dedicated listener on port
`8091`. It uses a separate HTTP handler, so agent hostnames cannot reach the
admin API or static UI through this listener. Host lookup uses the request's
`Host` header and returns the same not-found response for an unknown or
ambiguous host. The listener reserves `/.agenthive/` for AgentHive and does
not forward other paths under that prefix. Configure `publicURL` as described
in the [installation guide](../admin/install.md) when the chart's fallback
URL does not match the public AgentHive URL.

## Webhook definitions {#webhook-definitions}

Webhook definitions are namespaced `AgentWebhook` custom resources in
AgentHive's own namespace. Their authentication secrets are stored separately
as Kubernetes Secrets with an owner reference to the definition. Secret
values are write-only: create and rotation return a generated value once when
AgentHive generated it, while pasted values are never echoed. Definition
summaries expose only whether a secret exists. The webhook audit record
contains the actor, action, status, definition ID and reason, never event
bodies, headers or secret values. See the [webhook API guide](../api/guides/webhooks.md)
for management behavior and delivery details. The sender-facing
`POST /hooks/{id}` endpoint uses its configured token or raw-body signature as
the credential and is available only when AgentHive has an authenticated owner
context (`auth.mode` is not `none`). In proxy mode, expose only the
`POST /hooks/*` route without proxy sign-in; keep webhook management routes
protected.
Delivery history stores validated variable values and task identifiers, never
the payload, signature, duplicate key or secret. Webhooks run as their saved
owner after AgentHive rechecks that owner's current role and target access.

Owners can read and change their definitions. Administrators can see all
definitions and may disable or delete another owner's definition. They cannot
change its prompt, filters, target or secret, and cannot run its dry-run test.
Instance-scoped API keys cannot use webhook management routes. The routes
return `404` when `auth.mode=none`; webhook management is available only with
an authenticated mode.

The chart grants CRUD access to `agentwebhooks` in its `agenthive` namespaced
Role. The AgentHive service account uses its existing ClusterRole to create,
update, read and delete Kubernetes Secrets. If an installation manages
AgentHive RBAC externally, add the `agentwebhooks` rule to the namespaced
Role before upgrading to a version that manages webhook definitions. Restrict
Kubernetes access to the AgentHive namespace because a Kubernetes
administrator can read webhook secrets directly.

Teams are namespaced `Team` custom resources. The AgentHive service account
needs `get`, `list`, `create`, `update` and `delete` on `teams.agenthive.io`.
The chart includes this rule in its namespaced Role. If you manage AgentHive
RBAC yourself, add the rule before upgrading. Teams is available only when
Chat is enabled with `chat.enabled: true` and sign-in is on. Agent-scoped API
keys cannot read or change teams, including keys with AgentHive access.

## Agent tags

User tags are visible to callers who can see the corresponding agent.
AgentHive builds the available tag list and its counts from only those
agents, so one user's tags are not exposed to another user through the UI
or filtered list. Admins can see all agents. The computed `owner:` system
tag is returned only to admins; the other system tags describe the agent's
type, mode, capabilities and parent relationship.

Tags are stored as labels on the Kubernetes AgentInstance custom
resource. Kubernetes users who can read those resources can read their
labels, so do not use tags for secrets or information that should be hidden
from cluster operators.

## Access control

- **Ownership enforcement.** In `auth.mode=local`, `auth.mode=oidc` or
  `auth.mode=proxy`, every instance route (`GET`, `PUT`, `DELETE`, terminal, browser, shell,
  logs, password) checks that the caller owns the instance or is an admin.
  Someone else's instance returns `404` with exactly the same body as an
  ID that doesn't exist — the response never reveals that the instance
  exists but belongs to someone else. Admins reach every instance; the
  audit line for an admin acting on another user's instance carries
  `"crossUser": true` and `target.owner` (see [Audit log](#audit-log)
  below).
- **Persistent-agent tasks follow instance ownership.** Only the instance
  owner or an admin may use its task endpoints. Read-only API keys can list
  tasks and read task metadata, but cannot submit or delete a task and cannot
  access the sensitive `/output`, `/logs`, or `/handoff` routes. Handoff
  reads follow the same owner, admin, and direct-child instance-key checks as
  `/output`; an instance key cannot read a sibling or grandchild handoff. Task
  requests and output tails are stored in owner-referenced ConfigMaps; status
  exposes a bounded summary and up to 20 records. Prompts, output, and handoff
  bodies are not written to audit events. A handoff is text written by the
  child agent, so the parent must treat it as untrusted input. Starts and
  cancellation requests are recorded as `task.start` and `task.cancel`. See the [task API](../api/index.md).
  When an instance key is limited to templates, task rounds on its children
  cannot add repositories; children use the repositories configured by their
  template. Continuations, handoff requests, workdirs and timeouts remain
  available.
- **Helper questions are not private.** See [Helper questions](#helper-questions).
- **Personal and shared resources follow the authenticated subject.** In
  `auth.mode=local`, `auth.mode=oidc` or `auth.mode=proxy`, credentials and
  saved repositories are personal by default and are visible only to their
  owner; administrators can see all resources. Shared credentials and repositories can be listed and
  attached by every user. Sharing a credential does not revoke copies already
  made into instance namespaces; detach it from an instance to remove its
  copied Secret on reconciliation. Keep Kubernetes access to AgentHive's and
  instance namespaces restricted accordingly, since namespace access can
  bypass the UI's per-user visibility rules and expose copied secret material.
- **Admins can unshare anything, but share only their own or unowned
  objects.** Sharing publishes a credential's value to every user, so an
  admin can't share another user's personal credential or repository.
  Unsharing only narrows access, so any admin can unshare any shared
  credential or repository -- including one shared under a subject nobody
  can sign in as any more (after an `auth.mode` switch, or a removed admin).
- **File credentials follow the same access rules.** Their stored content is
  write-only in the Credentials page and API, and is copied into a per-agent
  Kubernetes Secret when attached. A file credential cannot be deleted while
  an agent uses it; detach it first.
- **Moving ownership is admin-only and audited.** `POST /api/owners/rekey`
  moves every object one subject owns to another; the new owner gets full
  control of them, including the instances' terminals and the personal
  credentials' use (never their values through the API). It writes one
  audit line with target `{"kind": "owner", "name": "<from> -> <to>"}`.
- **Sharing a credential discloses its value.** Attaching a shared
  credential copies its value into the instance's own Secret in `hive-<id>`,
  and from there into the agent's environment. Any user who attaches a
  shared credential can read its value from their agent's terminal.
  Unsharing doesn't revoke copies already in running agents — rotate the
  credential value to revoke it.
- **Credential editing is replace-only.** The API and UI never read stored
  credential values back for editing. Edit dialogs open with empty fields and
  a "stored value hidden" placeholder; leaving a field empty preserves its
  stored value. (What you type into the SSH key fields is shown as plain text
  so you can check a pasted key; env values and registry passwords stay masked
  while typing.) An edit changes the
  central library only; attached instance copies refresh through normal
  instance Update.
- **Admins can't attach another user's personal credential.** If an admin
  tries to attach a credential that belongs to another user (not shared,
  not unowned), the API returns the same "unknown credential" error as a
  dangling reference, so it doesn't reveal that the ID exists. Foreign and
  unknown credential IDs get identical errors.
- **Saved configs are personal and never shared.** Claude/Codex snapshots can
  contain login and session history. Users can restore their own configs.
  Admins may restore any user's config by stable ID; ID lookups do not grant
  admins broader name lookup, which remains limited to their own and unowned
  (`owner: none:`) configs. The create dialog identifies another owner's
  config to admins. A cross-user restore writes this audit line:
  `saved-config: admin <actor> restored "<config-name>" (id <config-id>, owner <owner>) into instance <instance-name>`.
  It records identifiers and ownership, never config contents or credentials.
  Restoring a task-mode config happens once when its config PVC is created;
  reruns keep and reuse that PVC without extracting the snapshot again. A
  saved login may be stale or its credential rotated since the snapshot, so
  save a fresh config when needed.
- **User field gating (issue #228).** In `auth.mode=local`, `auth.mode=oidc` or
  `auth.mode=proxy`,
  non-admin users cannot set certain instance fields by default: hostname
  overrides (`ingressHost`, `codeServerHost`, `browserHost`,
  `opencodeTerminalHost`), buildkit (`capabilities.buildkit` — runs buildkitd
  in a separate `hive-<id>-build` namespace; default isolation is
  rootless, non-privileged, no `hostPID`), the k8s sandbox
  (`capabilities.k8s-sandbox` — separate namespace with the scoped
  `agenthive-sandbox` ClusterRole, which excludes `bind`/escalate), and
  runtime class (controlled by an admin-set allowlist with a default).
  These controls live at `PUT /api/settings/user-field-gating`
  (admin-only). An admin can toggle each one to allow non-admin users to
  set the corresponding field. De-escalation (turning off buildkit or
  sandbox) is always allowed for any user. Existing instances keep their
  values; gating only applies to Create and Update operations. In
  `auth.mode=none` everyone is admin, so gating has no effect.
- **Node scheduling (issue #793).** Node selectors and tolerations on agent
  pods are controlled by a separate admin toggle at
  `PUT /api/settings/node-scheduling`. When enabled, users can set
  `nodeSelector` (up to 20 label key-value pairs) and `tolerations` (up to
  20 entries) per agent. A toleration with an empty `key` and
  `operator: Exists` tolerates every taint, including the control-plane
  taint, allowing agent pods to run on nodes that would otherwise reject
  them. When disabled (the default), non-empty values are rejected. Existing
  agents keep running and show **Update available**; their next edit or
  update clears the stored values and removes them from the pods. Because a
  toleration can place an agent on a tainted node, including a node pool
  intended to be isolated, admins should enable this setting only when users
  are trusted to choose scheduling rules.

## The embedded terminal, shell and browser

- **Terminal tab names are checked twice.** The API accepts only names
  matching `^[a-z0-9][a-z0-9-]{0,31}$`, both in the sessions routes and in
  the terminal's `?arg=` parameter, and the `agenthive-session` launcher in
  the pod checks the name again, because a direct Ingress to the agent's
  terminal reaches ttyd without passing through the API. Creating a
  detached session is selected by an environment variable that only the
  API's `exec` sets, not by an argument, so a URL can't request it.
- **Terminal and browser path tokens as bearer links.** The tokenized
  paths (`…/terminal/t/<token>/`, `…/browser/t/<token>/`) act as
  short-lived bearer links: whoever has the token acts as the subject
  it was minted for, on that one instance. A token is a
  12-hour (local mode) or 1-hour (proxy mode), HMAC-SHA256-signed claim
  bound to the instance ID and the caller's subject. Every request still
  checks that this subject owns the instance (or is an admin), so a token
  stops working as soon as the instance is transferred to another owner,
  deleted, or, in local mode, the user is removed. A token for one
  instance is refused on any other.
- **Terminal and browser proxies use a capability token for iframe auth.**
  The bare paths (`/api/instances/{name}/terminal/`, `…/browser/`)
  authenticate the caller via the normal session (cookie or `auth.mode`)
  and redirect (302) to a tokenized path
  (`…/terminal/t/<token>/`, `…/browser/t/<token>/`). The token is a
  short-lived (12 h), HMAC-SHA256-signed claim bound to the instance ID
  and the caller's subject. Once the redirect has happened, the iframe's
  requests carry only this token — no session cookie — so even if the
  iframe's content could make authenticated requests, it would only have
  the token scoped to that one instance. When a token expires, the proxy
  returns 401; reloading the tab goes through the bare path again and gets
  a fresh token. The signing key (32 random bytes) lives in the Secret
  `agenthive-proxy-token-key` in AgentHive's namespace, created on first
  start, so tokens survive restarts and are shared by replicas. Deleting
  that Secret and restarting AgentHive rotates the key and invalidates
  every outstanding token.
- **Terminal and browser proxies sandbox content in an opaque origin.** The
  terminal (`/terminal/`) and browser (`/browser/`) embedded views are
  delivered inside sandboxed iframes with
  `Content-Security-Policy: sandbox allow-scripts; frame-ancestors 'self'`.
  This gives the iframe an opaque origin (`window.origin === null`),
  preventing it from accessing the parent page or making authenticated
  requests to AgentHive's API. The sandbox also prevents any JavaScript
  running in the terminal or browser sidecar from stealing session cookies
  or performing cross-origin attacks against the AgentHive UI.
  `frame-ancestors 'self'` ensures only AgentHive itself can frame these
  pages, preventing clickjacking.
- **AgentHive's own pages can be framed only by AgentHive.** The UI
  and the built-in docs are served with
  `Content-Security-Policy: frame-ancestors 'self'`.
- **Extension surface proxies also sandbox content.** Extension surfaces
  with `proxy: true` (such as the web share) are proxied through
  `GET /api/instances/{id}/surfaces/{capability}/{key}/` and delivered in a
  sandboxed iframe with
  `Content-Security-Policy: sandbox allow-scripts allow-downloads; frame-ancestors 'self'`.
  The `allow-downloads` directive lets the browser deliver file downloads
  from the share. `allow-same-origin` is deliberately excluded: the page
  must not see the AgentHive origin. The proxy strips caller credentials
  and injects the surface's HTTP Basic auth server-side. Upstream
  `WWW-Authenticate` headers are removed so the surface's login prompt
  doesn't reach the user. Access follows AgentHive's own authorization:
  whoever can see the agent can open the surface. In `auth.mode: none`,
  the proxied path is as open as the rest of the API.
- **Only the protected IDE can be framed from AgentHive's main URL.** The
  code-server IDE on its own hostname gets
  `Content-Security-Policy: frame-ancestors 'self' <AgentHive-origin>` only
  when AgentHive sign-in is available, the IDE host and main URL share a
  registrable domain, and no sign-in issue blocks that URL. The policy keeps
  `'self'` so code-server can frame its own webviews. Every other agent-host
  page, including other IDE protection modes, keeps `frame-ancestors 'none'`.
  AgentHive preserves any framing policy sent by the upstream as an additional
  policy, so the upstream can further restrict framing.
- **The framed IDE cannot use the viewer's AgentHive session.** It loads from
  the agent's hostname, a different origin from AgentHive. Browser same-origin
  rules prevent it from reading the AgentHive page or its host-only session
  cookie. AgentHive's own sign-in pages may be framed by AgentHive, while
  redirects and refusal pages on the agent hostname use the same IDE-only
  framing rule. The agent-host session cookie remains `SameSite=Lax`.
- **Terminal and browser proxies strip caller credentials.** AgentHive's
  reverse proxies for the terminal (`/terminal/`) and browser (`/browser/`)
  embedded views strip the caller's cookies, `Authorization` and identity
  headers (e.g. `X-Forwarded-User`, `Cf-Access-Jwt-Assertion`) before
  forwarding to the agent pod, so an authenticating proxy's credentials
  never reach the agent's ttyd or browser sidecar. Upstream `Set-Cookie`
  headers are also stripped to prevent cookie collisions. The `Referer`
  header is stripped so the token (embedded in the URL path) never reaches
  the agent pod either.
- **HTML injection for clipboard and sandbox compatibility.** AgentHive
  injects a small script into the terminal's HTML page to handle clipboard
  operations (Ctrl+C copy, OSC 52 writes) via `postMessage` to the parent,
  since the sandboxed iframe cannot access the parent's `window.term`
  directly. A separate shim script is injected into the browser sidecar's
  page to make `navigator.serviceWorker` and `localStorage` safe in the
  sandboxed context (noVNC depends on both). These scripts are embedded in
  the binary via `//go:embed` and only injected into `200 text/html`
  responses (not WebSocket upgrades or static assets).
- **`ah-open-url` bridge for terminal links.** Clicking a URL in the
  embedded terminal (TTY or Bash tab) opens it in a new browser tab. The
  sandboxed iframe cannot call `window.open()` directly (no `allow-popups`
  in the CSP sandbox), so the injected script replaces `window.open` with a
  stand-in that posts `{ type: "ah-open-url", url }` to the parent. The
  parent validates the URL before opening: it must parse as a valid URL,
  use only `http:` or `https:` schemes, be at most 2048 characters, and
  contain no user credentials (`user:pass@`). Rejected URLs produce a
  `console.warn` naming only the scheme. The Bash tab uses
  `@xterm/addon-web-links` with the same validation. The sandbox does not
  have `allow-popups` because that would let any JavaScript in the terminal
  page open windows without validation.
- **The dashboard has one Bash tab.** It uses `pods/exec` to start a
  `/bin/sh` session inside the container's `agent` container, which
  runs as UID 1000 (non-root). The shell does not start as root or drop
  privileges via `su-exec` — the container is already non-root from its
  `securityContext.runAsUser: 1000`. The shell runs `cd /workspace`
  before exec. The legacy API parameters `?as=root` and `?as=agent` are
  accepted for backward compatibility but have no effect. See
  `internal/instances/shell.go` and `internal/instances/shell_test.go`
  for the current implementation.
- **File uploads require owner access.** Upload requests use
  `Content-Type: application/octet-stream`; read-only API keys cannot upload.
  The Files tab can write to the uploads folder, workspace, `/tmp`, or the
  agent's config home. The config home is writable by the agent owner on
  purpose, and its files are included in saved configs. The server validates
  relative subfolders, rejecting path escapes and `.git` paths, and passes
  path values as positional shell arguments rather than interpolating them
  into a command. Read-only locations are refused. AgentHive keeps no local
  copy; upload audit records include the instance, destination, final path,
  and byte count, never file contents. The sandboxed TTY iframe cannot call
  the API directly; its parent validates messages before performing uploads.
- **opencode's own basic auth (`serverPassword`) is a thin guard**, inherited
  from the original opencode-docker chart's own assessment of it. AgentHive
  sign-in can protect the web UI URL for browser use; scripts and
  `opencode attach` from outside the cluster still need Password mode. A
  password-protected URL reachable from the internet should sit behind a
  real authenticating proxy.

## Inside an agent

Custom environment variable values are stored in the AgentInstance spec, not
in a Kubernetes Secret. Anyone with permission to read that resource can read
them; use an environment credential for secret values. File credential
contents are stored in AgentHive's credential Kubernetes Secrets and copied to a
`<release>-files` Kubernetes Secret in the agent namespace, mounted read-only
in agent containers. Saved configs do not include file credentials.

- **Agent CLIs from npm are verified against a pinned hash.** The
  `agent-cli-install` init container checks the npm package of Claude Code
  or Codex against the `sha512` integrity in the agent definition,
  independently of the registry. The package's own dependencies (the
  platform-specific CLI binary, about 400 MB) are resolved by npm at the
  exact versions the package names and verified against the registry's
  metadata, so they are trusted to the registry (or the mirror set as the
  npm registry). Agent definitions are admin-only.

- **Turning the toolbox off limits tools, it doesn't sandbox the agent.**
  Without the toolbox there's no git, ssh, curl, compilers or kubectl in
  the agent container, and AgentHive refuses repositories, SSH keys and the
  tool-driven capabilities for it. But the agent still runs code: Claude
  Code and Codex containers keep `node`/`npm` from their vendor
  `node:22-alpine` image, opencode keeps its own runtime, and egress is
  open (next point). Use it to keep an agent to chatting and editing files,
  not as an isolation boundary. For isolation, use a RuntimeClass (gVisor,
  Kata) and an egress policy.
- **The pod is the sandbox; Codex's inner sandbox is disabled.** AgentHive
  generates a system config at `/etc/codex/config.toml` that sets the
  top-level `sandbox_mode = "danger-full-access"` for Codex instances. Codex's own
  bubblewrap sandbox requires unprivileged user namespaces, which are not
  available under the restricted Pod Security Standards applied to agent
  pods (no `CAP_SYS_ADMIN`, RuntimeDefault seccomp). Without the sandbox
  disabled, every command the agent runs fails silently, making tools like
  `git` and `gh` appear missing. The Kubernetes pod itself provides the
  isolation boundary: the agent runs as UID 1000 with all capabilities
  dropped, in a namespace with network policies. Users who want Codex's
  sandbox   modes can re-enable them per session by changing `sandbox_mode` in
  `~/.codex/config.toml` (User layer, precedence 20 > System layer 10) or
  through `/permissions`. Commands will fail with a namespace error unless
  the pod security policy is relaxed.
- **Every command an agent runs sees all env vars.** AgentHive sets
  `[shell_environment_policy] ignore_default_excludes = true` in Codex's
  system config, so Codex commands see all environment variables, including
  attached env credentials and the LLM API key. This matches the behavior
  of Claude Code and opencode: credentials are attached to the agent's
  environment so the agent can use them (e.g. `GH_TOKEN` for `gh` CLI
  access). It means anything the agent runs — or a prompt-injected
  command — can read those variables. To limit exposure: attach only the
  credentials the agent actually needs, use narrowly scoped tokens with
  short lifetimes, and consider network policies to restrict where those
  credentials can be used. This applies to **all agent types**, not just
  Codex: Claude Code and opencode also expose all env vars to commands.
- **Agent service-account token (agent-only mount).** The agent pod has
  `automountServiceAccountToken: false` set at the pod level. When an
  extension that needs cluster API access is enabled (e.g. k8s-sandbox),
  the post-renderer adds an explicit projected volume (`agent-sa-token`)
  containing the SA token, the namespace file, and the root CA certificate,
  mounted read-only on **the `agent` container only** at
  `/var/run/secrets/kubernetes.io/serviceaccount`. Sidecar containers
  (browser, code-server, extension containers) never receive the token,
  and extension definitions cannot mount it. This prevents a compromised
  sidecar from using the agent's Kubernetes credentials.

## Kubernetes isolation

- **Instance names never become cluster object names** (since v0.3.0).
  Each instance lives in `hive-<id>`, with a random ID AgentHive picks, and
  its k8s sandbox (if enabled) in `hive-<id>-sandbox`. Whoever creates an
  instance can't choose a namespace name, so they can't squat or probe
  existing namespaces through it. AgentHive also never adopts or relabels a
  namespace that doesn't carry that instance's own
  `agenthive.io/instance-id` label: the sandbox RoleBinding
   (`agent-sa-sandbox` → `agenthive-sandbox` ClusterRole) can only ever
   land in a namespace AgentHive created for that instance.

### Namespaces and Pod Security Admission {#namespaces-and-pod-security-admission}

Each instance can span several namespaces:

| Namespace | PSA enforce | PSA audit/warn | Purpose |
|---|---|---|---|
| `hive-<id>` | `restricted` | `restricted` | Agent pod, sidecars (browser, code-server), init containers |
| `hive-<id>-build` | `privileged` | `restricted` | buildkitd Deployment + Service + PVC (required for rootless buildkitd's Unconfined seccomp/AppArmor) |
| `hive-<id>-sandbox` | `restricted` (default, configurable to `baseline`) | `restricted` | Agent-deployed workloads via k8s-sandbox capability |
| `hive-<id>-registry` | `restricted` | `restricted` | Container registry Deployment + Service + PVC (registry:2, on port 5000) |
| `hive-<id>-<cap>` | definition's `podSecurity` (≤ `baseline`) | `restricted` | Capability namespace for extensions with a `namespace` block (e.g. registry) |

The browser sidecar (full or headless) runs under `restricted` PSA and no
longer forces the agent namespace down to `baseline`. Buildkitd no longer
affects the agent namespace — it always runs in `hive-<id>-build` with
PSA `privileged`, regardless of isolation mode.

The sandbox namespace defaults to `restricted`. Set it to `baseline`
through the Settings API when workloads need to run as root (for example,
container images that require root privileges at startup).

### Image build Jobs

AgentHive runs image recipe builds as Kubernetes Jobs in the dedicated
`agenthive-builds` namespace. The namespace uses Pod Security Admission
`privileged` because rootless BuildKit needs Unconfined seccomp and AppArmor
profiles; this does not make the build container privileged. The pod runs the
Harness-selected BuildKit image's rootless variant as UID/GID 1000, drops all
capabilities except `SETUID` and `SETGID`, and uses a pod user namespace
(`hostUsers: false`) when the fleet BuildKit `userNamespace` setting is on.
The image's `rootlesskit` entrypoint starts BuildKit. With the setting on,
subordinate ID maps are mounted from a namespace ConfigMap and BuildKit runs
as a non-root process inside the pod-local user namespace. With the setting
off, the Job leaves `hostUsers` unset, omits those mounts and runs BuildKit
without `--oci-worker-no-process-sandbox`, matching the per-agent BuildKit
behavior.

The namespace has a ResourceQuota and LimitRange sized for one build pod
(requests 500m CPU, 1 GiB memory, and 5 GiB ephemeral storage; limits 2 CPU,
4 GiB memory, and 20 GiB ephemeral storage), plus a default-deny ingress
NetworkPolicy. Builds need outbound access to fetch base images and build
inputs; egress is not restricted by that policy. Each build's registry
credentials are copied to a Kubernetes Secret mounted only by its Job. The
Secret is deleted when the build finishes or is cancelled; build history
retains status and output metadata, never the credential value.

**AgentHive namespace PSA:** The chart does not set PSA labels on the
`agenthive` namespace. Since the AgentHive Deployment runs non-root with
RuntimeDefault seccomp/AppArmor and a read-only root filesystem, admins
should label it `restricted`:

```sh
kubectl label ns agenthive \
  pod-security.kubernetes.io/enforce=restricted \
  pod-security.kubernetes.io/audit=restricted \
  pod-security.kubernetes.io/warn=restricted \
  --overwrite
```

### Network policies

[Network isolation](../admin/network.md) explains how to configure these.

- **Isolation between instance namespaces (`networkPolicy.mode`).**
  Every instance namespace gets a `default-deny-ingress` policy plus allow
  rules for the agent's UI ports, derived from its agent definition and
  enabled capability surfaces, through
  `allow-exposed-ports`. What `allow-exposed-ports` admits depends on the live
  network policy mode:
  - **`open` (the default):** the UI ports from any source, as before #229.
    Every pod in the cluster can reach every agent's UI port; the per-instance
    password is the only barrier.
  - **`restricted`** (effective with `auth.mode` `local`, `oidc` or `proxy`;
    under `none`, the effective mode remains `open`): the UI ports only from the
    instance's own namespace, its sandbox namespace, AgentHive's namespace
    (terminal, browser and edit-session proxies) and each peer in the saved
    ingress peer list. Another user's agent is denied everywhere.
  - **`restricted-cilium`**: the same restrictions, plus Cilium's `ingress`
    entity. This supports Cilium Gateway API proxies on the host network,
    which standard NetworkPolicy peers cannot select.

  The live setting is initialized from `networkPolicy.mode`, or the legacy
  `networkPolicy.exposedPorts` if `mode` is empty, and
  `networkPolicy.ingressFrom` on the first start without a stored setting;
  after that the stored setting wins over chart values. A save on the
  Settings page reconciles every agent, sandbox and capability namespace
  before it returns.

  buildkitd runs in the separate `hive-<id>-build` namespace, not in the
  agent's namespace. Its NetworkPolicy (`buildkitd-networkpolicy.yaml`)
  allows ingress on `:1234` only from pods in `hive-<id>` with the label
  `agenthive.io/buildkit-client: "true"`. Sandbox workloads cannot reach
  buildkitd: the build-namespace NP's `namespaceSelector` targets
  `hive-<id>` only, and the agent SA has no RBAC in `hive-<id>` to create
  pods with that label there.

  The registry now runs in its own namespace `hive-<id>-registry` (PSA
  `restricted`), not in the agent namespace. Access is controlled by
  `allow-registry-from-agent` and `allow-registry-from-buildkit`
  NetworkPolicies in the registry namespace (TCP 5000, from this agent's
  pod and its buildkitd only). Other agents and other namespaces cannot
  reach it.

  These are standard `NetworkPolicy` objects, so they need a CNI that
  enforces them (Calico, Cilium, kube-router, ...). On a non-enforcing CNI
  (plain flannel) they're silently a no-op and agents can reach each
  other's registry and buildkitd, which have no auth of their own: don't
  give users buildkit or the registry on such a cluster. AgentHive labels
  every policy it manages with `app.kubernetes.io/managed-by: agenthive` and
  updates or deletes only those managed objects. Saving the live setting
  applies it to existing managed namespaces, including sandbox and
  capability namespaces; new namespaces receive the current policy when
  they are created. Startup reconciliation also corrects existing sandbox
  policies to match the saved peer list, including removing policies when
  the list is empty.
- **Cilium Gateway (`restricted-cilium`).** Cilium's Gateway API proxy
  runs on the host network, so no standard
  `namespaceSelector`/`podSelector`/`ipBlock` peer matches its traffic, and
  in plain `restricted` mode agents' public hostnames through it time out.
  In `restricted-cilium` mode, each instance namespace also gets an
  `allow-gateway-ingress` `CiliumNetworkPolicy` allowing
  `fromEntities: [ingress]` on the UI ports, and each sandbox namespace one
  on all ports. The mode can only be chosen when the CiliumNetworkPolicy
  CRD exists. Leaving it deletes AgentHive's own `allow-gateway-ingress`
  objects (labelled `app.kubernetes.io/managed-by: agenthive`) and leaves
  foreign ones alone. The chart always grants AgentHive the `cilium.io`
  RBAC for this, whether or not Cilium is installed. The deprecated chart
  value `networkPolicy.ciliumGatewayIngress` only affects the first seed of
  the setting (see above).
- **Egress from instance namespaces is open by default.** The
  default-deny `NetworkPolicy` AgentHive applies only covers *ingress*.
  Agents need outbound access to git remotes, package registries, and
  LLM APIs. The **Agent egress** switch on the **Network** page can
  restrict outbound traffic with egress presets. See
  [Agent egress presets](../admin/network.md#agent-egress-presets).

  Under **Restricted**, each agent namespace gets a default-deny egress
  policy, DNS access, the connections its capabilities need, and its
  presets. The sandbox namespace receives the same rules. Every
  capability keeps its internal connections (agent to buildkitd,
  registry, kube-apiserver, AgentHive API, DNS) through separate allow
  policies that presets cannot remove. Agents with no presets keep only
  these internal connections.

  The **EgressPreset** custom resource stores named, reusable lists of
  egress allow rules. Built-in presets include **Internet only** (public
  IPs except private ranges) and **Unrestricted** (all IPs). Admins write
  rules as YAML (`NetworkPolicyEgressRule` objects) and can add Cilium-only
  host-name rules. Attach modes (Required, Default, Optional) control how
  presets reach agents. Preset changes apply live without restart.

  **Egress proxy boundary.** When enabled for an agent, AgentHive sets the
  standard HTTP proxy variables and applies policies that block direct public
  egress. The proxy permits public destinations and rejects private addresses;
  HTTPS remains encrypted through its CONNECT tunnel. The proxy is not a data
  loss prevention control: it can reach any public host, so an agent can still
  send data to public services. Database protocols, UDP, and HTTP/3 do not use
  it, and programs that ignore proxy variables have no public internet access
  while proxy policies are active. Owner and preset `noProxy` entries, plus
  presets that open the internet directly, can intentionally create direct
  paths. Required mode rejects adding direct-Internet presets; existing ones
  stay stored but do not apply. The cluster network plugin must enforce
  NetworkPolicies for the direct-egress barrier to work.

   **Sandbox egress guard.** Agents with the Kubernetes sandbox capability
   have admin-level access to their sandbox namespace, including the ability
   to create NetworkPolicies. Without protection, an agent could create an
   egress NetworkPolicy to bypass the Restricted setting. AgentHive prevents
   this with a Kubernetes `ValidatingAdmissionPolicy` (requires Kubernetes
   1.30+): in sandbox namespaces labelled `agenthive.io/egress-locked: "true"`,
   agents may only create ingress-only NetworkPolicies (`policyTypes:
   ["Ingress"]`, no egress rules). AgentHive-managed policies (labelled
   `app.kubernetes.io/managed-by: agenthive`) cannot be modified or deleted
   by agents. The policy also blocks CiliumNetworkPolicies and Calico
   network policies (`crd.projectcalico.org`, `projectcalico.org`) in
   locked namespaces.

   The admission policy matches requests from service accounts whose
   username starts with `system:serviceaccount:hive-`, covering agent,
   sandbox and build namespaces. AgentHive's own service account, cluster
   admins, and kube-system controllers are exempt because they do not use
   `hive-*` service accounts. Agents cannot bypass the guard by creating
   additional service accounts within the sandbox.

   When AgentHive switches an agent to Restricted, it also removes egress
   rules from any unmanaged NetworkPolicies the agent previously created
   in its sandbox namespace. Egress-only policies are deleted; policies
   with both ingress and egress keep their ingress rules. Unmanaged
   CiliumNetworkPolicies that existed before the switch are left in place
   with a logged warning.

   On clusters older than 1.30, a warning appears during `helm upgrade`;
   avoid giving the Kubernetes sandbox capability to agents that need
   Restricted egress.

### In-cluster HTTPS

When `tls.internal.enabled` is true, AgentHive serves HTTPS on container port
`8443`, exposed as Kubernetes Service port `443`. AgentHive generates a CA whose DNS
name constraints cover the DNS names of the Kubernetes Service, with a 10-year validity period. Its
private key and the serving certificate are stored in the control-plane
Kubernetes Secret `agenthive-internal-tls`. The serving certificate is valid
for one year; the leader checks it every five minutes and renews it 30 days
before expiry without restarting the pod.

Agents receive only the CA certificate, through a Kubernetes ConfigMap in their namespace;
they do not receive the CA private key. When `auth.networkPolicy.enabled` is
false, a client that can reach AgentHive may still choose plain HTTP on the Kubernetes Service
port `80`; enabling the HTTPS listener does not disable that port.

### Agent backup transfers {#agent-backup-transfers}

An agent backup's helper pod uploads the volumes to `PUT /internal/transfers/{id}`.
AgentHive serves this route only on the in-cluster HTTPS port (`8443`); on
port `8080` it answers `404`. The route accepts nothing but the transfer's
own token: no sign-in, no API key. Each backup gets a new 256-bit token in a
Kubernetes Secret next to the helper pod, owned by the pod and mounted into it
as a file, never as an environment variable or a command-line argument.
AgentHive compares the token in constant time and accepts it once. It stops
working when the transfer ends, or when AgentHive falls back to the
Kubernetes API because the pod didn't connect within 30 seconds; a late
upload gets `404`. The request log writes the path as
`/internal/transfers/<id>`, and the token never appears in a log or an event.

The helper pod mounts the agent's volumes read-only and checks AgentHive's
certificate against the CA in its namespace. A NetworkPolicy lets it reach
only AgentHive's pods on `8443`, and DNS, for the time of the backup.

A restore from an agent backup file works the other way round. The helper
pod fetches each volume with `GET /internal/transfers/{id}/volumes/{role}`,
under the same rules: the in-cluster HTTPS port only, a new 256-bit token in
a Secret mounted as a file, and each volume served once. The token stops
working when the restore ends or falls back to the Kubernetes API.
AgentHive checks every entry of the file before it sends the entry to the
pod:

- names are relative and inside their volume;
- entries are only files, directories, and symbolic and hard links;
- hard links stay inside their volume;
- no entry is written through a symbolic link of the file.

Each volume is unpacked by its own `tar -x`, run as UID 1000, in its own
directory. A crafted file can only write into the volumes of the new agent,
which its owner can already do from that agent's terminal. The upload routes
take `multipart/form-data` only with the header `X-AgentHive-Upload: 1`.
An HTML form can't send that header, so a page on the same site as
AgentHive, such as an agent's own page, can't make a signed-in browser send
a restore.

### Optional cert-manager source

The chart can create a cert-manager `Certificate` from an existing `Issuer`
or `ClusterIssuer`. The cert-manager CRDs must be installed before enabling
this option. AgentHive reads the resulting certificate and its CA, either
from the issued Secret's `ca.crt` or from the configured `caFrom` ConfigMap
or Secret. It keeps serving the current certificate if the Certificate or CA
is unavailable.

When the certificate source or CA changes, AgentHive first publishes both
CA certificates to every managed agent namespace. After all namespaces have
the bundle for five minutes, it switches the serving certificate. It keeps
both CA certificates published for 24 hours before removing the old one.
The transition state is saved across AgentHive restarts. A CA rotation from
the same cert-manager source follows the same process. Administrators can
see readiness, phase, fingerprints and timestamps under **Settings →
Cluster status → Internal TLS**; this status does not return certificate or key data. The
AgentHive controller has read-only access to cert-manager `Certificate`
resources. See [Switch the certificate source](../admin/install.md#internal-tls-certificate-source)
for switching sources and returning to the built-in certificate.

The built-in CA is valid for 10 years. AgentHive starts automatic rotation
one year before it expires. Administrators can also start a rotation from
**Settings → Cluster status → Internal TLS → Rotate CA…**, or with
`POST /api/settings/internal-tls/rotate`. Both paths publish the old and new
CAs for five minutes before switching the serving certificate, then retain
both CAs for 24 hours before retiring the old CA. Agents that read
`AGENTHIVE_CA_FILE` for each connection, such as `curl --cacert`, keep working
throughout. A long-running program that loaded the CA file before the rotation
started has only the old CA, so its connections fail once the new certificate
is served (five minutes after publication); restart it, or have it reload the
file. When cert-manager manages
the certificate, the route returns `409` (`cert_manager`); cert-manager
continues to renew it. If the built-in Secret is deleted, AgentHive recreates
it while retaining the persisted CA in the published trust bundle during the
recovery overlap. After a CA private key is leaked, rotate the CA, then
retire the old CA immediately with `POST /api/settings/internal-tls/retire`
or the **Retire old CA now** button in Settings once the switch has happened
(phase `retiring`). This removes the old CA from every agent's trust bundle
at once; programs that haven't re-read the CA file since the switch will fail
TLS to AgentHive until they reload it.

### Capability namespaces and extensions

- **Capability namespaces (`hive-<id>-<shortName>`).** Extensions that
  declare a `namespace` block in their `AgentCapability` definition
  (registry, k8s-sandbox, …) run in a dedicated namespace. Each one gets:
  Pod Security Admission ≤ `baseline` (the registry uses `restricted`);
  a ResourceQuota and LimitRange from the Harness defaults (Harness →
  Capabilities → *Namespace defaults*), where the definition's own
  `namespace.quota` overrides the quota per resource; a default-deny
  ingress NetworkPolicy; and per-peer allow policies from the definition's
  `access` entries (e.g. `allow-registry-from-agent`,
  `allow-registry-from-buildkit` on TCP 5000). The sandbox namespace also
  gets a RoleBinding (`agent-sa-sandbox`) to the `agenthive-sandbox`
  ClusterRole. Inline RBAC rules (`role.rules`) in capability definitions
  are refused until #192; only `agenthive-sandbox` is allowed as a
  `clusterRole`. The legacy `agent-sa-admin` binding (→ ClusterRole
  `admin`) is removed at startup from every AgentHive-labelled sandbox
  namespace.
- **Capability charts.** A chart that a definition installs into its
  capability namespace (today only the built-in `builtin://registry`) is
  rendered first and refused unless every object is one of an allowlist
  of namespaced Kubernetes kinds (Deployment, StatefulSet, Job, CronJob, Pod,
  Service, ConfigMap, Secret, PVC, ServiceAccount, PodDisruptionBudget,
  HorizontalPodAutoscaler) in that namespace. No cluster-scoped objects,
  DaemonSets, Ingress or HTTPRoutes (web UIs are AgentHive surfaces), and
  no LoadBalancer or NodePort Services. The chart is installed with
  AgentHive's own service account.
- **Extension post-renderer allowlists.** Extension definitions render
  into the agent pod through a post-renderer that enforces strict
  allowlists:
  - **Object kinds:** ConfigMap, Secret, Service (ClusterIP or headless
    only), PersistentVolumeClaim, Ingress, HTTPRoute (the kinds
    AgentHive's surfaces use). Cluster-scoped
    resources, DaemonSets, LoadBalancer and NodePort Services are blocked.
  - **Volumes:** `emptyDir`, `downwardAPI`, `secret`, `configMap`,
    `persistentVolumeClaim`, `projected` (secret/configMap/downwardAPI
    only).
  - **Templated secrets:** Secret references in extension templates
    (`{{ .secrets.<name> }}`, `{{ .surfaces.<key>.password }}`) render as
    `secretKeyRef` to an AgentHive-managed Secret
    (`<ns>-<id>-ext`). Extensions cannot create arbitrary Secrets:
    templated secrets only reach the `Secret` kind.

### Per-component privilege table {#per-component-privilege-table}

Every component runs with the minimum privileges it needs. The table below
summarizes the security posture of each container.

| Component | Runs as | Capabilities | Seccomp / AppArmor | Namespace (PSA) | SA token | Network |
|---|---|---|---|---|---|---|
| opencode (persistent) | UID/GID 1000, non-root | drop ALL | RuntimeDefault | `hive-<id>` (restricted) | agent-only (projected volume), no sidecar mount | default-deny ingress; `allow-exposed-ports` on UI ports |
| agent (Claude/Codex, persistent) | UID/GID 1000, non-root | drop ALL | RuntimeDefault | `hive-<id>` (restricted) | agent-only (projected volume), no sidecar mount | same as opencode |
| task (Kubernetes Job) | UID/GID 1000, non-root | drop ALL | RuntimeDefault | `hive-<id>` (restricted) | agent-only (projected volume), no sidecar mount | same as opencode |
| passwd-init (init) | UID/GID 1000, non-root | drop ALL | RuntimeDefault | `hive-<id>` | same pod | same pod |
| agent-runtime-copy (init) | UID/GID 1000, non-root | drop ALL | RuntimeDefault | `hive-<id>` | same pod | same pod |
| agent-tools-copy (init) | UID/GID 1000, non-root | drop ALL | RuntimeDefault | `hive-<id>` | same pod | same pod |
| ssh-stage (init) | UID/GID 1000, non-root | drop ALL | RuntimeDefault | `hive-<id>` | same pod | same pod |
| clone (Kubernetes Job) | UID 1000, non-root | drop ALL | RuntimeDefault | `hive-<id>` (restricted/baseline) | off | no dedicated NP |
| browser (sidecar, full or headless) | UID/GID 1000, non-root, readOnlyRootFS | drop ALL | RuntimeDefault | `hive-<id>` (**restricted**) | no token | port 5800 via `allow-exposed-ports` (full only); `:9222` (CDP) localhost-only |
| code-server (sidecar) | non-root | drop ALL | RuntimeDefault | `hive-<id>` (restricted/baseline) | no token | port 8080 via `allow-exposed-ports` |
| web-share (sidecar + init) | UID/GID 1000, non-root, readOnlyRootFS | drop ALL | RuntimeDefault | `hive-<id>` (**restricted**) | no token | port 8081 via `allow-exposed-ports` |
| registry | UID/GID 1000, non-root, readOnlyRootFS | drop ALL | RuntimeDefault | `hive-<id>-registry` (**restricted**) | off | `allow-registry-from-agent` and `allow-registry-from-buildkit` on TCP 5000 (this agent and its buildkitd only) |
| buildkitd (rootless, default) | UID/GID 1000 | drop ALL + SETUID, SETGID | **Unconfined** (both) | `hive-<id>-build` (**privileged**) | off | ingress `:1234` from agent ns with `agenthive.io/buildkit-client: "true"` |
| buildkitd (rootless, no userNS) | UID/GID 1000 | drop ALL + SETUID, SETGID | **Unconfined** (both) | `hive-<id>-build` (**privileged**) | off | same NP |
| buildkitd (kata) | root, privileged | no drop/add | none | `hive-<id>-build` (**privileged**) | off | same NP |
| buildkitd (privileged) | root, privileged | no drop/add | none | `hive-<id>-build` (**privileged**) | off | same NP |
| k8s sandbox namespace | N/A (agent-deployed) | N/A | N/A | `hive-<id>-sandbox` (restricted, configurable to baseline) | `agent-sa` → `agenthive-sandbox` ClusterRole | default-deny + per-peer allow policies |
| AgentHive Deployment | UID 1000, non-root, readOnlyRootFS | drop ALL | RuntimeDefault | `agenthive` (no PSA set by chart) | `agenthive` SA | no NP rendered by chart |

**Optional read-only root filesystem for an agent:** when
`readOnlyRootFilesystem` is enabled, the main agent container, passwd and
runtime/toolbox copy init containers, SSH staging init container, and the
clone Kubernetes Job's containers use a read-only root filesystem. Writable
paths needed by these workloads are mounted storage, including `/tmp`
(provided by an `emptyDir` volume). The browser sidecar and registry already
use a read-only root filesystem regardless of this option. Code-server and
BuildKit are not changed by the option. The setting is off by default; see
[All agent options](agent-options.md#read-only-root-filesystem).

**Why:**

- **Agent containers (all types)** run as UID 1000 with all
  capabilities dropped. No extra privileges are needed — the agent only
  edits files and runs user code. The service account token is mounted
  only when an extension that needs cluster API access is enabled
  (e.g. k8s-sandbox). The token is a projected volume mounted read-only
  on **the `agent` container only**; sidecars and extension containers
  never receive it, even when the token is active.
- **Init containers** (passwd-init, agent-runtime-copy, agent-tools-copy,
  ssh-stage) share the same minimal privilege model as the agent, and run
  to completion before the main containers start.
- **The clone Kubernetes Job** runs as UID 1000 with no SA token — it only needs to clone
  a git repository into an emptyDir volume at install time.
- **Browser (Chromium, full or headless)** runs as UID/GID 1000 with a
  read-only root filesystem and all capabilities dropped. Chromium's own
  sandbox is *disabled* (`--no-sandbox`): it needs user namespaces or a
  setuid helper, and the `restricted` Pod Security Standard (non-root,
  no added capabilities, seccomp `RuntimeDefault`) allows neither. This is
  a real trade-off, not a free one: a web page that exploits a Chromium
  renderer bug is contained only by the container, not by Chromium's
  per-process sandbox. Such code runs as UID 1000 in the browser
  container, without the agent's files (the containers share no volumes
  apart from their own emptyDirs) and without a Kubernetes token (the pod
  has `automountServiceAccountToken: false`), but **inside the agent pod's network
  namespace**: it can reach whatever the agent can reach over the network
  (`localhost` ports in the pod, and the destinations the instance's
  network policy allows). Point the browser at sites you'd let the agent
  itself talk to. The browser shows an "unsupported command-line flag:
  --no-sandbox" warning bar at the top of each session because of this;
  the bar itself is cosmetic. The
  full browser image (with noVNC) and the headless image (CDP only) both
  run under `restricted` PSA — the browser no longer forces the agent
  namespace down from `restricted` to `baseline`.
- **code-server** runs non-root with all capabilities dropped. It only
  serves the VS Code web UI.
- **Web share** runs rclone's static file server as UID 1000 with a
  read-only root filesystem and all capabilities dropped. It mounts the
  workspace **read-only** and serves only `/workspace/public` (created by
  its init container), behind HTTP Basic auth with the surface password.
  The content is agent-written and may include HTML and JavaScript, so it
  is served from the share's own host, never from AgentHive's origin: a
  page there can't call the AgentHive API with the viewer's session.
- **Registry** runs non-root with a read-only root filesystem. It lives
  in a dedicated namespace `hive-<id>-registry` (PSA `restricted`) with
  its own NetworkPolicies: `allow-registry-from-agent` and
  `allow-registry-from-buildkit` on TCP 5000, from the agent's pod and
  its buildkitd only. It has no SA token and is not reachable from other
  agents or namespaces.
- **buildkitd (rootless, default)** runs as UID 1000 with `SETUID`/`SETGID`
  (needed for user namespace mapping). Seccomp and AppArmor are
  Unconfined because rootless buildkitd requires syscalls that baseline
  PSA would block. The separate `hive-<id>-build` namespace carries PSA
  `privileged` to allow this. With pod user namespaces (`hostUsers:
  false`), UID 0 inside a build container is *not* root on the node —
  it maps to a high UID range defined in subuid/subgid ConfigMaps.
  `allowPrivilegeEscalation` is left unset (not `false`) because
  `no_new_privs` breaks the `newuidmap` binary that pod user namespaces
  require. The `docker-config` Secret with registry credentials is
  written into the build namespace by AgentHive at provision time.
- **buildkitd (kata)** runs a privileged container inside a lightweight
  VM via a RuntimeClass (opt-in). The `privileged: true` applies inside
  the VM, not on the host node. Kata requires a RuntimeClass to be
  configured on the cluster.
- **buildkitd (privileged)** is an escape hatch giving the build full
  node access. Use only when rootless cannot handle a particular build.
- **k8s sandbox** uses the scoped `agenthive-sandbox` ClusterRole which
  allows creating workloads, ConfigMaps, Secrets, Services (ClusterIP
  only), and related resources — but explicitly excludes `bind` and
  escalate on ClusterRoles. Sandbox workloads cannot reach buildkitd:
  the build-namespace NP targets `hive-<id>` only, and the agent SA has
  no RBAC in `hive-<id>` to create pods with the required label there.
- **AgentHive Deployment** runs non-root with a read-only root
  filesystem. Its ClusterRole grants cluster-wide access to specific
  resource types (see below).

## AgentHive's permissions {#agenthive-rbac-and-compromise-impact}

- **AgentHive's ServiceAccount is powerful.** It needs cluster-scoped
  create/delete on Namespaces (it provisions new ones on demand) plus
  create/update/delete on Secrets, ConfigMaps, Kubernetes StatefulSets, etc. *within*
  whatever namespace it's operating on -- including, as of [Raw container
  shell](https://github.com/vadimzharov/agenthive/blob/main/docs/architecture.md#raw-container-shell), `pods/exec` (`create`), meaning AgentHive's own
  backend can open a shell in *any* pod matching that rule (as that
  container's user, which is root in many pods), cluster-wide, not just the ones it provisions itself. See the
  [AgentHive RBAC and compromise impact](#agenthive-rbac-and-compromise-impact)
  section for the full rule-by-rule breakdown and compromise analysis. Its
  AgentInstance controller also **watches** Kubernetes StatefulSets and Jobs
  cluster-wide, but caches only the ones labelled
  `agenthive.io/instance-id` (the agents' own). The agent list cache watches
  Kubernetes Pods, persistent volume claims, namespaces, Secrets and
  ConfigMaps cluster-wide using the same instance-ID label selector. Selectors
  reduce normal cached content; they are not an authorization boundary.
  Secrets and ConfigMaps are cached as metadata only, without their data
  payloads. The ClusterRole therefore needs `watch` on these five kinds in
  addition to its existing `get` and `list` permissions.
- When optional agent metrics are enabled, the AgentHive ClusterRole also
  grants `get` and `list` on `pods` in `metrics.k8s.io` so it can read the
  metrics-server API. It does not read APIService objects. This rule is absent
  when `metrics.enabled` is false. When any agent has a Kubernetes sandbox, the
  collector also lists ResourceQuotas cluster-wide once per collection to
  draw the sandbox's quota line; that uses the ResourceQuota `list` rule
  below.
- **AgentHive's own namespace holds its records and some secret material.**
  See the [Storage reference](storage.md#secret-material-and-apis) for the
  storage inventory and sensitive-data boundaries. A namespaced Role (`charts/agenthive/templates/role.yaml`) grants it the
  `AgentInstance` resources and their status, the Lease
  `agenthive-controller` for leader election, and events. Anyone who can
  edit `AgentInstance`s there effectively controls what AgentHive deploys,
  so treat write access to that namespace like admin access to AgentHive.
  Passwords set through the API pass through a short-lived Secret
  `agenthive-pending-<id>` there on their way to the instance, and are
  never written into the `AgentInstance` itself; the Secret is deleted
  once applied. The `agentinstances.agenthive.io` CRD is cluster-scoped
  and kept on `helm uninstall` (see
  [Uninstall](../admin/uninstall.md)).
- **AgentHive can read and patch PersistentVolumes cluster-wide.** The
  ClusterRole grants `persistentvolumes` `get`/`list`/`patch` so a
  `retain` delete can set `persistentVolumeReclaimPolicy: Retain` and
  label the PVs. It's not limited to AgentHive's own PVs: with `patch`,
  AgentHive could change the reclaim policy (or `claimRef`) of any PV in
  the cluster. It can't create or delete PVs. In practice it only patches
  the PVs bound to PVCs in an instance namespace it's deleting. If your
  installation manages RBAC outside the chart, add this rule on upgrade,
  or `retain` deletes stay stuck in `Deleting` (retrying) until you do;
  without it, `delete`-policy instances are unaffected.

The AgentHive Deployment's ClusterRole (`agenthive`) grants cluster-wide
access to specific resource types. Key rules:

- **Namespaces:** full CRUD — creates and deletes instance namespaces on
  demand.
- **Secrets:** get/list/create/update/patch/delete — manages SSH keys,
  environment credentials, server auth, buildkit TLS certificates, and
  Helm release storage across all namespaces.
- **ConfigMaps:** full CRUD — desired-state Store and chart ConfigMaps.
- **Workloads** (Kubernetes StatefulSets, Deployments, Jobs, Pods): full CRUD plus
  `pods/log` and `pods/exec` — manages instance pods, clone hooks, task
  jobs, and the raw container shell feature.
- **Services, NetworkPolicies, Ingresses, CiliumNetworkPolicies,
  HTTPRoutes:** full CRUD — per-instance network isolation and public
  hostnames.
- **PersistentVolumeClaims, PersistentVolumes:** PVC full CRUD; PV
  get/list/patch — buildkitd cache, clone workspace, and retain-policy
  volume lifecycle.
- **ServiceAccounts:** get/create/update/patch/delete — creates `agent-sa`
  per instance; `patch` required for Helm upgrades when the SA's live
  state diverges from the rendered manifest (#305).
- **RoleBindings:** get/create/update/delete — creates sandbox
  RoleBindings; no `patch` needed (Go code uses `Update`, not `Patch`,
  and the instance chart renders no RoleBinding).
- **ClusterRoles:** `bind` scoped to
  `resourceNames: ["agenthive-sandbox"]` — satisfies the Kubernetes RBAC
  escalation check required to bind the `agenthive-sandbox` ClusterRole
  to an agent's ServiceAccount.
- **ResourceQuotas, LimitRanges, StorageClasses, RuntimeClasses, Nodes,
  Events:** get/list (and create/update for quotas/ranges) — Settings
  dropdowns, node feature checks, and per-namespace resource limits.

**Compromise impact:** The ClusterRole includes cluster-wide `secrets`
get/list, meaning a compromised AgentHive can read every Secret in every
namespace on the cluster. It can also create a new namespace labelled PSA
`privileged` and deploy a privileged pod into it, gaining root on a node.
**Compromising AgentHive is effectively equivalent to compromising the
cluster.**

Mitigations:
- Keep the `agenthive` namespace labelled PSA `restricted` (see above).
- Limit who can `exec` into the AgentHive pod or read Secrets in the
  `agenthive` namespace.
- Use `auth.mode=local`, `auth.mode=oidc` or `auth.mode=proxy` rather than
  `none` on any cluster shared with untrusted users.
- Protect admin accounts and API keys with the same rigor as cluster
  admin credentials.

### Sandbox permission sets {#sandbox-permission-sets}

Administrators may define additive namespaced RBAC rules for sandbox agents.
AgentHive installs the fixed `agenthive-sandbox-rbac` ClusterRole and has
`bind` on that exact named role. In code, it binds that ClusterRole only in
sandbox namespaces, then creates Roles from validated permission sets there.
AgentHive already has cluster-wide `create` on RoleBindings, so in RBAC terms
it could bind the fixed role in any namespace; the application limits this
operation to sandbox namespaces. The added ClusterRole permissions let
AgentHive create namespaced Roles with arbitrary namespaced rules wherever it
binds this role. It still cannot create ClusterRoles or ClusterRoleBindings,
and a Role cannot grant cluster-scoped access. Treat permission set authors as
administrators with authority to expand agent access inside sandbox namespaces.

## Data, deletion and retention

File credentials: deleting the agent namespace removes the agent's
`<release>-files` copy; deleting the library credential, which needs it
detached from every agent first, removes the source.

- **The Status tab shows container logs and cluster events.** For an
  instance that isn't healthy, `GET /api/instances/{name}/details` (the
  agent page's Status tab) returns the last 20 log lines of a
  crash-looping or failed container, events from the instance's namespace
  and its sandbox, and each pod's container states. A failed clone's git
  error is also stored in the instance's `status.steps`. AgentHive removes
  credentials embedded in http(s) URLs (`https://user:token@host`) from all
  of these, and never reads Secrets or environment values for them. Still,
  an agent can print anything to its own log, and whoever can reach the
  dashboard can read those lines (as they could through the Bash shells anyway).
  For this, the ClusterRole grants `events` `get`/`list` cluster-wide, next
  to the `pods/log` `get` it already had.
- **Deleting an instance is not recoverable by default.** It deletes the
  whole namespace, which takes its PVCs (and, with most StorageClasses'
  `reclaimPolicy: Delete`, the underlying volumes) down with it. The UI
  requires an explicit confirm click; the API requires `?confirm=true`.
  An instance with `volumeRetentionPolicy: retain` keeps the PVs behind its
  `config`, `data` and `workspace` (and `code-server-data`) volumes instead
  -- see [Retained volumes](https://github.com/vadimzharov/agenthive/blob/main/docs/architecture.md#retained-volumes).
- **Deletion protection applies to AgentHive API requests only.** Owners and
  admins can toggle it; while enabled, AgentHive refuses API deletion until
  it is turned off. A Kubernetes administrator can still delete the
  `AgentInstance` resource or its namespace directly; the teardown finalizer
  handles cleanup but does not enforce this API setting.
- **Webhook task agents run as their webhook owner.** Template visibility,
  credential access and create-field restrictions are checked again for each
  delivery. Webhook-created task agents carry a webhook label for capacity and
  cleanup checks; they never inherit a persistent agent's parent relationship.
- **Retained volumes outlive the instance's access controls.** A retained
  PV is a cluster-scoped object holding everything the agent had: the
  workspace, session history, and the agent's config directory, which can
  contain tokens the agent wrote there (e.g. a CLI login). Once its
  namespace is gone, nothing in AgentHive tracks or cleans it up; anyone
  who can create a PVC that binds it (`spec.volumeName`) after its
  `claimRef` is cleared can read that data. Treat retained PVs like
  backups: find them with `kubectl get pv -l agenthive.io/instance-id`,
  and delete them (reclaim policy back to `Delete` first, so the backing
  volume goes too) when they're no longer needed.

### Finished-task workspace helper {#finished-task-workspace-helper}

Opening a finished task workspace creates a temporary helper pod in the instance namespace. It runs the agent-tools image as uid 1000 with a read-only root filesystem, no service-account token, and a writable `/tmp`. It mounts the task's workspace and only the credentials attached to that task; the UI/API expose credential names only, never Secret data. The helper is removed on close, after 30 minutes idle, or at its eight-hour maximum lifetime. The controller's reaper runs leader-only and checks the instance ID, namespace and deterministic helper name before deleting a pod. Following an AgentHive restart, the in-memory idle clock starts again from the helper pod's creation time.

Workspace API routes follow normal instance owner authorization. Read-only API keys can read `GET .../workspace` status, while opening/closing (`POST`/`DELETE`) and the shell WebSocket are denied. The shell route is sensitive and is not available to read-only keys.

## Built-in documentation access {#built-in-documentation-access}

The `/docs/` product guide and `/docs/api/` reference are public routes in
AgentHive's application auth layer, including when `auth.mode=local` or
`auth.mode=proxy`. In proxy mode, the proxy itself may still authenticate
requests. If the documentation should be private, enforce that at the network
or proxy boundary; do not rely on the AgentHive login page to protect `/docs/`.

## Audit log {#audit-log}

Every mutating API call, every sensitive read (terminal, terminal history, shell, browser,
password, logs, saved-config edit session and shell), every login attempt,
and every `401`/`403` produces one JSON line on stdout:

```json
{"audit":true,"time":"2026-11-19T18:02:11Z","requestId":"7f3c…",
 "actor":{"subject":"local:alice","role":"user","via":"local"},
 "action":"PUT /api/instances/{id}",
 "target":{"kind":"instance","id":"k7x2m9pq4rtz","name":"dev","owner":"local:alice"},
 "status":200,"client":"192.0.2.10"}
```

- **`crossUser: true`** when an admin acts on another user's resource,
  so those accesses are easy to filter (the key is absent otherwise).
- **`action`** is the route pattern (e.g. `PUT /api/instances/{id}`), not
  the raw URL, so it never carries IDs in the path.
- **`sensitive: true`** on terminal, terminal-history, shell, browser, password, logs, and
  edit-session shell routes.
- **Never recorded:** request or response bodies, secret values, passwords,
  tokens, cookies. For settings, the names of the fields that changed, not
  their values.

Without a log collector (Loki, ELK, `kubectl logs -f`), history only lasts
as long as the pod's log buffer. To collect them, filter on `"audit":true`
in your log pipeline. The `"audit":true` key is always present, so a simple
JSON filter is enough.

## Telegram capability {#telegram-capability}

The Telegram capability sends messages and files outbound to Telegram's
servers. Consider the following when using it:

- **Messages and files leave the cluster.** Everything the agent sends
  through Telegram reaches Telegram's infrastructure. The capability is
  one-way: the agent cannot read replies.
- **The bot token is write-only.** `TELEGRAM_BOT_TOKEN` is stored in an
  environment credential (a Kubernetes Secret) and is never returned by the
  API or shown in the UI. The skill feeds it to `curl` through standard
  input, so it does not appear in process lists.
- **The agent can read the token.** It's an environment variable in the
  agent's container, so anyone who can give the agent instructions can use
  the bot and send data to its chat. Use a bot created only for this
  purpose.
- **Opt-in per agent.** The capability is not enabled by default. An agent
  must have both the Telegram capability and an attached env credential
  with `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID`. Without the required
  keys, the server refuses to turn the capability on.
- **Rate limiting.** Telegram returns 429 when the bot sends too many
  messages. The skill helper reports the `retry_after` value from the
  response so the agent can wait before retrying.

## See also

- [Security model](../concepts/security-model.md): the overview.
- [The harness](../concepts/harness.md): what every agent's environment is
  made of.
- [Network isolation](../admin/network.md) and
  [Sign-in setup](../admin/sign-in.md): configuring these controls.
- [API reference](../api/index.md): secret write/read behavior and
  sensitive data routes.
- `charts/agenthive/templates/clusterrole.yaml`: the exact RBAC AgentHive
  gets.


## IDE access to agent credentials

The code-server capability normally shares only the workspace with the agent. Its optional **Use the agent’s configuration** setting, available for Claude Code, Codex and pi, also shares the agent's environment, credentials, home/config/data and read-only tool mounts with IDE users. It defaults off. Anyone who can use the IDE password can act with the attached agent credentials, so keep that password restricted and enable sharing only for trusted users. The IDE's own `PASSWORD` value takes precedence over a same-named agent variable.

Restoring needs an admin's sign-in; API keys are refused regardless of
scope. The archive is uploaded with a 512 MiB limit and stored, still
encrypted, in a hidden directory on the saved-configs volume, readable by
AgentHive only (mode `0600`). It is deleted after the restore or after 24
hours, and never goes into a backup. The passphrase is sent with the preview
and the apply in the request body, kept in memory only while they run, and
never stored or logged. Saved configs from a backup never replace a file. During an active restore, changing
API requests and webhook deliveries receive `503` with `Retry-After`; this
prevents new work from being added while restored records are being written.
