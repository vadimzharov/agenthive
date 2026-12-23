# Users and access

In `auth.mode=local`, `auth.mode=oidc` and `auth.mode=proxy`, AgentHive has
users, with an **admin** or **user** role. This page covers what each role
sees, who owns what, what admins can stop users from setting, and API keys.
[Sign-in setup](sign-in.md) covers
setting up an auth mode, and the [security reference](../reference/security.md) covers the
full access model.

## Roles {#multi-user}

The UI adapts to your role: admins see everything, non-admin users see only
their own resources. In `auth.mode=none` everyone is an admin and none of
the multi-user features appear.

### Logging in with local accounts {#logging-in-local-mode}

![Login page](../images/login.png)

With `auth.mode=local`, the first thing you see is the login page. Enter your
username and password. On first start, AgentHive creates an initial admin
account; read its credentials from the `agenthive-initial-admin` Secret
(see [Local accounts](sign-in.md#local-accounts)). When local accounts are
enabled alongside OIDC, the same form appears below the identity-provider
button. Users can choose either sign-in method; their local and OIDC
identities remain separate until an admin moves their resources in
**Settings → Users and access**.

After logging in, the sidebar shows your username and a **Logout** button.

### OIDC mode {#oidc-mode-sidebar}

With `auth.mode=oidc`, the sign-in page has a **Sign in with …** button. It
opens your identity provider's sign-in flow and returns you to AgentHive
after sign-in.

The **Logout** button ends your AgentHive session and, when the identity
provider supports it, signs you out there too. The provider then returns you
to the AgentHive sign-in page. If your AgentHive session expires, the
sign-in page appears; sign in again to continue. An active identity-provider
session may let you back in without another prompt.

### Proxy mode {#proxy-mode-sidebar}

In `auth.mode=proxy`, the sidebar shows your email or name (from the proxy's
identity headers), but no **Logout** button — the proxy owns the session.

If your session expires, the UI shows **Session expired** with a **Reload**
button. Reloading redirects you to the proxy's login flow.

![Session expired view](../images/session-expired.png)

For this to work, the proxy must answer unauthenticated API calls with `401`
(not a redirect). For oauth2-proxy, set `--api-route=^/api/`.

### Non-admin users

Non-admin users see a restricted set of pages in the sidebar: **Agents**,
**Credentials**, **API keys**, **Repositories** and **Saved configs**. The **Settings**
and **Harness** pages are hidden entirely — those are admin-only. The API keys
page is available in local, OIDC and proxy auth modes.

If a request is refused anyway (for example, an admin demoted you while the
page was open), the UI shows **Access denied** -- "You don't have permission
to view this resource." -- and the server stays the authority either way.

Non-admin users can create agents, manage their own credentials, repositories
and saved configs, but cannot change fleet-wide settings, manage the Harness
catalog, or access another user's resources. See the [security reference](../reference/security.md#access-control)
for the full access model.

**Per-user agent quota.** Each user has a limit on how many agents they can
have at once (persistent agents and running task agents). The default and
per-user overrides are configured in **Settings → Users and access**. When a user
reaches the limit, creating another agent is rejected with a quota error. See
[Settings](settings.md#agent-quota) for details.

## Owners and visibility {#owners-and-visibility}

In `local`, `oidc` and `proxy` mode, each instance has an owner — the user who
created it. Under the instance name, the table shows "by alice" (or
"Unowned" for instances created in `none` mode that haven't been assigned).

![Admin agents table with each owner under the instance name](../images/admin-table.png)

**Non-admin users** see only their own agents. They can't see, open, or
change another user's agents.

![Non-admin agents view](../images/alice-agents.png)

**Admins** see all agents, with the owner under each name, and get an owner
filter dropdown (All owners / Mine / Unowned / per user). The filter applies to
both the table and the Hive view, and is remembered in the browser.

![Admin owner filter — Mine (empty)](../images/admin-filter-mine-empty.png)

![Admin Hive view filtered by owner](../images/admin-hive-filter-bob.png)

### Change owner

Admins can transfer an instance to another user with the **Change owner**
button (row action). The dialog suggests known users who can sign in, with
their name and email when available, plus **Unowned**. You can also type any
subject directly; suggestions do not restrict the target. If the owner list
cannot be loaded, the field remains available for free text. If the target user
already has an instance with the same name, the transfer fails with `409`
(per-owner name uniqueness). An invalid subject returns `400`. The owner is
entered as a subject: `local:<user>`, `header:<user>`, `jwt:<issuer>#<sub>`,
or `none:` for unowned.

After a successful transfer, the previous owner loses access immediately,
including terminal and browser links they already had open.

### Owner banner

When an admin opens another user's agent page, a banner at the top says
"You're viewing alice's agent". For unowned agents, it says "an unowned
agent".

![Banner — viewing another user's agent](../images/09-banner-bob.png)

![Banner — unowned agent](../images/08-banner-unowned.png)

In `auth.mode=none`, none of this appears: there's no Owner column, no
filter, no banner, and no Change owner button.

![None mode — no owner UI](../images/10-none-mode.png)

## Field gating for non-admin users

In `auth.mode=local`, `auth.mode=oidc` and `auth.mode=proxy`, non-admin users
can't set certain instance fields by default. An admin controls what's allowed in **Settings → Agent policies →
What users may set**. The gated fields and what a non-admin sees:

- **Hostname overrides:** read-only, "Set by an admin". The user gets the
  ID-derived default hostname.
- **Buildkit** and **Kubernetes sandbox:** shown as "(admin-only)" and
  disabled. The user can still turn them off if they're already on.
- **Images:** the agent image must be the agent type's default (the dialog
  shows it read-only), and the tools image must be the fleet default or one
  from the Harness catalog -- no free-text images.
- **Runtime class:** a dropdown with "default (<class>)" plus the admin's
  allowlist.

If a non-admin sends a request with a gated field set, the API returns `403`
with the field name. In the dialog, the refused field is outlined in red.

In `auth.mode=none` everyone is admin, so field gating has no effect.

## API keys

![API keys page with a documentation example key](../images/api-keys.png)

The **API keys** page is available in `auth.mode=local`, `auth.mode=oidc` and
`auth.mode=proxy` (both for admins and non-admin users). In `auth.mode=none`
the page is hidden and API key routes return 404.

**Create** generates a new key. The bearer token (`ahk_<id>_<secret>`) is
shown **once** in the create dialog and is never returned by the API again.
The key has a mandatory expiry (default 30 days, maximum 90 days, admin
configurable on the Settings page). A maximum of 10 active keys per user is
enforced.

**Scopes:** each key is either `full` (same rights as the owning user) or
`read-only` (GET-only on an allowlisted set of routes; sensitive settings
like `k8s-sandbox` are excluded).

**Revoke** removes a key immediately. Revocation requires session or proxy
auth — you cannot revoke a key using that key itself. Non-admins can only
revoke their own keys.

**Auth mode binding.** A key only authenticates when the owner's subject
belongs to the current identity namespace (`local:` in local mode,
`header:` in proxy sharedSecret, `jwt:<issuer>#…` in OIDC or proxy JWT mode).
When a switch changes that identity, the key stops authenticating (it returns
401 on use) and appears as inactive in the list. OIDC and proxy JWT mode with
the same issuer preserve the identity, so keys keep working across that
switch.

**`lastUsed` cadence.** The `lastUsedAt` field is updated at most once per
hour, so it is approximate and cannot serve as an exact audit trail. For
precise audit logging, use the AgentHive audit log.

See the [API-key threat model](../reference/security.md#api-key-threat-model) for the full
threat model.

To use an API key from a coding agent on your own machine (rather than from
the AgentHive web UI), see the [local coding agent guide](../use/local-coding-agent.md).
