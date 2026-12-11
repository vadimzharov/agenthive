# Sign-in setup

The `auth.mode` chart value decides how people sign in to AgentHive. It's
required, with no default:

| `auth.mode` | Who can sign in | Use it when |
|---|---|---|
| `none` | Nobody signs in; whoever reaches the UI or API is an admin. | Only you can reach AgentHive: a port-forward, a VPN, a home lab. |
| `local` | Built-in accounts, with a login page. | A small team, no identity provider. |
| `proxy` | Whoever your authenticating proxy lets through (oauth2-proxy, Pomerium, Cloudflare Access, ...). | You already have single sign-on. |

In `local` and `proxy` mode, AgentHive has users with an **admin** or
**user** role, and users see only their own agents, credentials,
repositories and saved configs; see
[Users and access](users-and-access.md). In `none` mode, none of that
exists.

## Local accounts {#local-accounts}

With `auth.mode=local`, AgentHive keeps users in a Kubernetes Secret in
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

Sessions last 12 hours. Failed logins are rate-limited per user and IP
address. See the [security reference](../reference/security.md#local-accounts)
for the details.

## An authenticating proxy {#proxy-mode}

With `auth.mode=proxy`, an authenticating proxy in front of AgentHive signs
people in and tells AgentHive who they are. Admins are the members of
`auth.adminGroups` or the users listed in `auth.adminUsers` (by email or
username); setting neither is an error. There are two ways for AgentHive to
trust the proxy.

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
    adminGroups: [hive-admins]     # groups that are admin (auth.adminGroups)
    adminUsers: [alice@example.com] # users that are admin (auth.adminUsers)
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

- **Let the terminal and browser frames through.** The agent page's TTY,
  Bash and Browser tabs load in frames whose requests carry a short-lived
  token in the path instead of a login. The proxy must not require a login
  for `GET` requests matching `^/api/instances/[^/]+/(terminal|browser)/t/`,
  or the terminal shows "Press ⏎ to Reconnect". For Pomerium, add a
  separate route with `allow_public_unauthenticated_access: true` for these
  paths; for Cloudflare Access, a Bypass policy on a path-scoped
  application.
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
- `--api-route=^/api/`: `401` for API calls instead of a redirect;
- `--cookie-refresh` shorter than the ID token's lifetime (e.g. `50m` for a
  1-hour token), since AgentHive rejects an expired token;
- `--cookie-domain` unset, so the cookie stays host-only.

To let only the proxy reach AgentHive, see
[Network isolation](network.md#restrict-who-can-reach-agenthive).

## Switching auth.mode on an existing install {#switching-authmode}

Everything a user owns (agents, credentials, repositories, saved configs) is
stored under their *identity*, and the identity depends on the mode:
`none:` in `none` mode, `local:<user>` in `local` mode, `jwt:<issuer>#<sub>`
or `header:<user>` in `proxy` mode. Switching modes gives every user a new
identity:

- **`none` → `local` or `proxy`:** everything stays owned by `none:`
  ("Unowned", visible to admins only). Admins hand things out with
  **Change owner**, sharing, or the bulk move below (from `none:`).
- **`local` ↔ `proxy` (either direction):** things stay owned by the old
  identities, which nobody can sign in as any more. Users see nothing of
  theirs until an admin moves it.

To move a user's things to their new identity:

1. Have the user sign in once under the new mode.
2. In **Settings → Owners**, find their old identity (marked *Can't sign in
   with the current auth mode*), click **Move to…**, pick their new
   identity, **Preview**, then **Move**.
3. If the new identity already owns something with the same name, nothing
   moves and the clashing names are listed: rename or delete one side and
   try again.

Running agents keep running through all of this; nothing restarts. Switching
modes also deactivates every API key; see
[API keys](users-and-access.md#api-keys).
