# Sign-in setup

The `auth.mode` chart value decides how people sign in to AgentHive. It's
required, with no default:

| `auth.mode` | Who can sign in | Use it when |
|---|---|---|
| `none` | Nobody signs in; whoever reaches the UI or API is an admin. | Only you can reach AgentHive: a port-forward, a VPN, a home lab. |
| `local` | Built-in accounts, with a login page. | A small team, no identity provider. |
| `oidc` | Whoever your identity provider lets through (Keycloak, Dex, Okta, Entra ID, Google, Authentik, ...). Optionally, local accounts too. | You want single sign-on without deploying a separate proxy. |
| `proxy` | Whoever your authenticating proxy lets through (oauth2-proxy, Pomerium, Cloudflare Access, ...). | You already have an authenticating proxy in front of other services. |

In `local`, `oidc` and `proxy` mode, AgentHive has users with an **admin** or
**user** role, and users see only their own agents, credentials,
repositories and saved configs; see
[Users and access](users-and-access.md). In `none` mode, none of that
exists.

## Local accounts {#local-accounts}

With `auth.mode=local`, or with local accounts enabled alongside OIDC,
AgentHive keeps users in a Kubernetes Secret in
htpasswd format, bcrypt hashes only. On first start it creates that Secret
with one admin user (the first entry of `auth.local.adminUsers`, `admin`
by default) and a random password, which it stores in the Secret
`agenthive-initial-admin`. Read it with:

```sh
kubectl -n agenthive get secret agenthive-initial-admin -o jsonpath='{.data.username}' | base64 -d
kubectl -n agenthive get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d
```

The initial admin is created only once: if the users Secret already exists
(for example, from a previous install), there's no initial admin.

**Local mode needs HTTPS**, or a `kubectl port-forward` to `localhost`.
The session cookie is marked `Secure`, so browsers don't send it over plain
HTTP, and signing in would fail.

### Add or change users

Write the htpasswd content to the Secret. The command below replaces the
Secret's whole content, so **start from the current users**: a file holding
only the new user would delete everyone else, the admin included.

```sh
# Current users (keeps the admin and everyone else)
kubectl -n agenthive get secret agenthive-local-users \
  -o jsonpath='{.data.htpasswd}' | base64 -d > /tmp/htpasswd
# Add a user (htpasswd -nbB produces bcrypt). To change a password, delete
# that user's line first, then add it again.
htpasswd -nbB bob 'some-password' >> /tmp/htpasswd
kubectl -n agenthive create secret generic agenthive-local-users \
  --from-file=htpasswd=/tmp/htpasswd --dry-run=client -o yaml | kubectl apply -f -
rm /tmp/htpasswd
```

AgentHive watches the Secret and picks up changes within seconds, with no
restart. Changing a user's password signs them out everywhere.

| Chart value | Default | What it does |
|---|---|---|
| `auth.local.adminUsers` | `[admin]` | Usernames that get the admin role. Only the first is used for the initial admin. |
| `auth.local.usersSecret` | `agenthive-local-users` | The Secret holding the htpasswd content. |
| `auth.local.enabled` | `false` | Allow local accounts alongside OIDC. Only applies with `auth.mode=oidc`. |

Sessions last 12 hours. Failed logins are rate-limited per user and IP
address. See the [security reference](../reference/security.md#local-accounts)
for the details.

## An authenticating proxy {#proxy-mode}

With `auth.mode=proxy`, an authenticating proxy in front of AgentHive signs
people in and tells AgentHive who they are. Admins are the members of
`auth.adminGroups` or the users listed in `auth.adminUsers` (by email or
username); setting neither is an error. These top-level `auth` keys are the
recommended settings. The legacy `auth.proxy.adminGroups` and
`auth.proxy.adminUsers` keys still work in proxy mode. If a legacy list is
non-empty, it takes precedence over its top-level counterpart; otherwise the
top-level list is used. There are two ways for AgentHive to trust the proxy.

**`trust: jwt` (recommended).** The proxy forwards the signed ID token,
and AgentHive checks its signature against your identity provider's keys:

```yaml
auth:
  mode: proxy
  proxy:
    trust: jwt
    jwt:
      header: Authorization        # "Bearer <token>" (default)
      issuerURL: https://sso.example.com/realms/x  # OIDC discovery
      # OR an explicit JWKS URL (Cloudflare Access, Pomerium):
      # jwksURL: https://team.cloudflareaccess.com/cdn-cgi/access/certs
      audience: agenthive           # client ID / AUD tag
      claims:                       # where to find the identity in the token
        subject: sub
        email: email
        name: name
        groups: groups              # or "realm_access.roles" for Keycloak
  adminGroups: [hive-admins]
  adminUsers: [alice@example.com]
```

**`trust: sharedSecret` (fallback).** The proxy sends a secret value in a
header, plus identity headers. It's weaker: one static value, which leaks
if anything logs request headers. Create a Kubernetes Secret with the value
(key `secret`), then:

```yaml
auth:
  mode: proxy
  proxy:
    trust: sharedSecret
    sharedSecret:
      existingSecret: agenthive-proxy-secret  # key "secret"
      header: X-AgentHive-Proxy-Auth
      userHeader: Remote-User
      emailHeader: Remote-Email
      groupsHeader: Remote-Groups
  adminGroups: [hive-admins]
  adminUsers: [alice@example.com]
```

AgentHive reads the shared secret once at startup: restart it after
rotating the value.

### Proxy settings AgentHive needs

Whatever proxy you use:

- **Let webhook deliveries through without sign-in.** Add a public route for
  `POST /hooks/*`; the configured webhook signature or token authenticates
  each request. Keep `/api/webhooks` behind normal sign-in because it manages
  definitions and secrets. In oauth2-proxy, use
  `--skip-auth-route=POST=^/hooks/` (the option accepts `method=path_regex`).
  For Pomerium, create a path-scoped public route for `/hooks/*`.
- **Let the terminal and browser frames through.** The agent page's TTY,
  Bash and Browser tabs load in frames whose requests carry a short-lived
  token in the path instead of a login. The proxy must not require a login
  for `GET` requests matching `^/api/instances/[^/]+/(terminal|browser)/t/`,
  or the terminal shows "Press ⏎ to Reconnect". For Pomerium, add a
  separate route with `allow_public_unauthenticated_access: true` for these
  paths; for Cloudflare Access, a Bypass policy on a path-scoped
  application.
- **Let the `ah` downloads through.** People download the `ah` command-line
  client from `GET /downloads/ah/*` with `curl`, which can't sign in. The
  files are public builds of the version you run; skip sign-in for `GET`
  requests matching `^/downloads/ah/`.
- **Answer API calls with `401`, not a redirect.** When a session expires,
  AgentHive shows **Session expired** with a **Reload** button, which takes
  you to the proxy's login. That only works if the proxy answers
  unauthenticated API calls with `401`. A redirect to the identity provider
  makes the browser's request fail, and the UI shows "Failed to fetch"
  instead.
- **Keep the proxy's cookie host-only** (no `Domain` attribute). Agents'
  public hostnames (`hive-<id>-tty.<domain>`) share your parent domain, so a
  cookie scoped to `.example.com` would be sent straight to agent pods,
  past AgentHive.

There's no **Logout** button in proxy mode: the proxy owns the session.

**oauth2-proxy example.** Run oauth2-proxy in front of AgentHive (as the
upstream, or through your ingress's `auth_request`) with:

- `--pass-authorization-header`: forwards the ID token as
  `Authorization: Bearer …`, which AgentHive verifies
  (`auth.proxy.jwt.audience` is the client ID);
- `--skip-auth-route=GET=^/api/instances/[^/]+/(terminal|browser)/t/`: the
  terminal and browser frames;
- `--skip-auth-route=POST=^/hooks/`: signed webhook deliveries;
- `--skip-auth-route=GET=^/downloads/ah/`: the `ah` downloads;
- `--api-route=^/api/`: `401` for API calls instead of a redirect;
- `--cookie-refresh` shorter than the ID token's lifetime (e.g. `50m` for a
  1-hour token), since AgentHive rejects an expired token;
- `--cookie-domain` unset, so the cookie stays host-only.

To let only the proxy reach AgentHive, see
[Network isolation](network.md#restrict-who-can-reach-agenthive).

## OIDC mode {#oidc-mode}

With `auth.mode=oidc`, AgentHive itself handles sign-in through an OpenID
Connect identity provider (Keycloak, Dex, Okta, Entra ID, Google,
Authentik, ...). No separate authenticating proxy is needed. AgentHive runs
the authorization-code flow with PKCE, verifies the ID token's signature
against the provider's keys, and keeps its own session cookie.

### Setup

1. **Register a client** at your identity provider. The redirect URI is
   `https://<agenthive-host>/api/auth/oidc/callback`. Use the
   authorization-code flow with PKCE. Add
   `https://<agenthive-host>/` as an allowed post-logout redirect URI so
   users return to AgentHive's sign-in page after logging out.

2. **Create a Kubernetes Secret** with the client secret:
   ```sh
   kubectl -n agenthive create secret generic agenthive-oidc \
     --from-literal=clientSecret='<your-client-secret>'
   ```

3. **Set the Helm values:**
   ```yaml
   auth:
     mode: oidc
     oidc:
       issuerURL: https://sso.example.com/realms/x
       clientID: agenthive
       existingSecret: agenthive-oidc
       redirectURL: https://agenthive.example.com/api/auth/oidc/callback
       displayName: Okta # optional; defaults to "SSO" on the sign-in button
       scopes: [openid, email, profile, groups]
     adminGroups: [hive-admins]
     adminUsers: [alice@example.com] # email requires email_verified: true
   ```

When signed out, AgentHive shows a sign-in page with a **Sign in with Okta**
button (or **Sign in with SSO** when `displayName` is empty). Set
`auth.local.enabled: true` to show the username/password form below the OIDC
button too. The page labels it **or sign in with a local account**. The button
starts sign-in with the identity provider and returns the user to the page
they originally requested. The optional `auth.oidc.displayName` value sets
the name shown on the button.

![The AgentHive sign-in page in OIDC mode, with a Sign in with Pocket ID button](../images/oidc-sign-in-page.png)

### Issuer behind a private CA

When the identity provider's TLS certificate is signed by a private CA not in
the system trust store, AgentHive needs the CA bundle to connect:

1. **Add the CA certificate to the same Kubernetes Secret** as the client
   secret (use a separate key, such as `ca.crt`):
   ```sh
   kubectl -n agenthive create secret generic agenthive-oidc \
     --from-literal=clientSecret='<your-client-secret>' \
     --from-file=ca.crt=/path/to/ca-bundle.pem
   ```

2. **Set `auth.oidc.caBundleKey`** to the key name:
   ```yaml
   auth:
     oidc:
       caBundleKey: ca.crt
   ```

The bundle is mounted into the AgentHive pod and used only for HTTPS to the
OIDC issuer (discovery document, JWKS, and token exchange). It does not
affect other outgoing calls. This setting only applies to OIDC mode; proxy
mode is not supported.

### Claims mapping

By default, AgentHive reads `sub`, `email`, `name`, and `groups` from the
ID token. For providers that nest group claims, use dotted notation:

```yaml
auth:
  oidc:
    claims:
      groups: realm_access.roles    # Keycloak
```

### Admin users

Admins are the members of `auth.adminGroups` (group membership) or the users
listed in `auth.adminUsers` (case-insensitive). In OIDC mode, an email
matches only when the ID token has `email_verified: true`; matching the
user's subject (`sub`) does not require email verification. At least one
must be set unless `auth.local.enabled: true`; local accounts can be used as
the administrator sign-in when there is no OIDC admin mapping. These values
are shared with proxy mode, where the proxy
identity's email or username is matched as provided by the trusted proxy.

If your identity provider does not send `email_verified`, use the user's
subject in `auth.adminUsers` or assign administrators with
`auth.adminGroups`. API keys retain whether the owner's email was verified
when the key was created; keys created before this check treat email as
unverified.

### Restricting sign-in

With a public identity provider such as Google, any account could sign in
and get a user record. Restrict who may sign in with
`auth.oidc.allowedGroups` and/or `auth.oidc.allowedEmailDomains`:

```yaml
auth:
  oidc:
    allowedGroups: [engineering]
    # or:
    # allowedEmailDomains: [example.com]
```

When either is set, a user must match at least one listed group or domain;
anyone else is refused after the callback and returned to the sign-in page
with a friendly message. The
chart's NOTES print a warning when both are empty.

**Email-domain matching requires `email_verified: true`** in the ID token.
If the claim is missing or false, the domain is not matched. Identity
providers that don't send `email_verified` (such as Entra ID) must use
`allowedGroups` instead.

### Session lifetime

The AgentHive session cookie lasts 12 hours by default
(`auth.oidc.sessionTTL`). There are no refresh tokens: when the session
expires, AgentHive shows its sign-in page. The user can sign in again, and
an active identity provider session may complete that sign-in without
another prompt. Role and group changes take effect on the next sign-in, so
up to the session lifetime after the last sign-in.

### Sign-out

The **Logout** button ends the AgentHive session and optionally redirects
to the identity provider for RP-initiated logout (via the
`end_session_endpoint` from discovery). AgentHive sends `id_token_hint`,
`client_id`, and `post_logout_redirect_uri` when it has a suitable ID token.
Register the AgentHive root URL as an allowed post-logout redirect URI at
the identity provider. When the provider returns to that URL, AgentHive
shows the sign-in page.

### One identity provider per install

AgentHive supports one identity provider per install. To federate several
providers, put Dex or Keycloak in front and configure AgentHive to use that
federation layer.

### When the identity provider is unreachable

AgentHive retries OIDC discovery in the background with capped exponential
backoff. Until discovery succeeds, the sign-in flow shows a retry page.
Existing sessions, API keys, and running agents keep working — they don't
depend on the identity provider.

### Troubleshooting

If sign-in fails, AgentHive returns to its sign-in page with a friendly
message. For privacy and safety, the page does not show text from the
identity provider. Check AgentHive's server log for a line starting with
`oidc:` that records the refusal reason, the provider error, and the
subject (when known).

## Switching auth.mode on an existing install {#switching-authmode}

Everything a user owns (agents, credentials, repositories, saved configs) is
stored under their *identity*, and the identity depends on the mode:
`none:` in `none` mode, `local:<user>` in `local` mode, and
`jwt:<issuer>#<sub>` or `header:<user>` in `proxy` mode. OIDC uses
`jwt:<issuer>#<sub>`. Switching modes gives every user a new identity unless
both modes use the same JWT issuer:

Before switching to `oidc` or `proxy`, set `auth.adminGroups` and/or
`auth.adminUsers` for the identity provider. The local `admin` account cannot
sign in in either mode, and both modes require at least one admin mapping;
without one, the chart rejects the configuration.

- **`none` → `local`, `oidc`, or `proxy`:** everything stays owned by
  `none:` ("Unowned", visible to admins only). Admins hand things out with
  **Change owner**, sharing, or the bulk move below (from `none:`).
- **`local` ↔ `oidc`, `local` ↔ `proxy`, or `oidc` ↔ `proxy` with a
  different identity:** things stay owned by the old identities, which
  nobody can sign in as any more. Users see nothing of theirs until an admin
  moves it.
- **`oidc` ↔ `proxy` (JWT) with the same IdP:** ownership is preserved
  because both modes use `jwt:<issuer>#<sub>`. No object move is needed:
  users sign in and see their things as before.

To move a user's things to their new identity:

1. Have the user sign in once under the new mode.
2. In **Settings → Users and access**, find their old identity (marked *Can't sign in
   with the current auth mode*), click **Move to…**, pick their new
   identity, **Preview**, then **Move**.
3. If the new identity already owns something with the same name, nothing
   moves and the clashing names are listed: rename or delete one side and
   try again.

Running agents keep running through all of this; nothing restarts. When a
switch changes a user's identity, their existing API keys stop authenticating;
users must create new keys after signing in. The OIDC ↔ proxy JWT switch with
the same issuer preserves identity and API keys. See
[API keys](users-and-access.md#api-keys).

### From local to OIDC

To move gradually while keeping local sign-in available, configure OIDC and
set `auth.local.enabled: true` in the same upgrade. Keep the local users
Secret and OIDC admin mapping available during the transition. Have each user
sign in with OIDC, then in **Settings → Users and access** move that user's agents and
other owned resources from `local:<user>` to their OIDC identity. Once all
users and administrators have moved and can sign in through OIDC, set
`auth.local.enabled: false` in a later upgrade. Existing local sessions and
API keys stop working when local auth is disabled.

Local accounts bypass the identity provider's MFA, offboarding and allowed
groups or domains. Keep them enabled only while needed, and protect their
passwords accordingly.

1. Register an OIDC client and its redirect URI at your identity provider;
   see [OIDC setup](#setup).
2. Create the Kubernetes Secret containing the client secret and configure
   the OIDC issuer, client ID and redirect URL.
3. Before switching, set `auth.adminGroups` and/or `auth.adminUsers` to
   identify the administrators in the identity provider. The local `admin`
   account cannot sign in in OIDC mode, and OIDC requires an administrator
   mapping. Set `auth.oidc.allowedGroups` and/or
   `auth.oidc.allowedEmailDomains` too if sign-in should be limited to a
   smaller group; see [Restricting sign-in](#restricting-sign-in).
4. Upgrade the Helm release with `auth.mode: oidc`. The local users Secret
   is left in place; switching modes does not remove it.
5. Have each user sign in once, then move their resources from the old
   `local:<user>` identity to the new `jwt:<issuer>#<sub>` identity in
   **Settings → Users and access**, as described above.
6. Have users create new API keys. Keys from local mode are deactivated
   when the auth mode changes.
