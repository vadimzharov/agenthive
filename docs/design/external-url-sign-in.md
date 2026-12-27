# Design note: AgentHive sign-in for external URLs, and extension pages inside AgentHive

Status: **Part 1 implemented** in v0.10.0 (#1217, AgentHive sign-in for
Terminal and Browser URLs). **Part 2 implemented** in v0.10.2 (#736,
extension pages inside AgentHive). Phase 5 item 1 (shared sign-in for custom
capability pages and the web share) is implemented in #1291 PR 1. #1291 PR 3
adds AgentHive sign-in for opencode's web UI; Phase 5 is complete. The choices made explicitly are under
[Decisions](#decisions).

**Part 2 result:** The web share works well in the sandbox proxy.
code-server does not: it requires session cookies (for login),
`localStorage` (for state), and potentially service workers — all blocked
by the sandbox with an opaque origin. code-server gets no tab under
AgentHive's URL and stays on its own hostname.

**Conclusion:** an agent's external URL can be protected by **AgentHive
sign-in** instead of only a generated password. Its hostname then routes to
a separate listener in AgentHive, which signs the user in through the main
AgentHive URL, checks access to the agent on every request, and forwards to
the agent. Each hostname has its own cookie; the main session cookie never
leaves the main URL. The terminal and the browser come first (v0.10.0).
Extension pages under AgentHive's own URL (#736, v0.10.1) use the sandbox
that the Terminal and Browser tabs already have. That fits the web share,
but probably not code-server, which gets its own hostname instead.

## Goals and non-goals

Goals:

- Opening an agent's URL needs an AgentHive session and access to that agent.
- Removing access, or deleting the agent, takes effect within a minute, also
  on open connections.
- An upgrade changes nothing for existing URLs.
- Installs without a wildcard domain get a way to open the web share (#736).

Non-goals:

- Sharing an agent with users who have no access to it.
- Signing in scripts. They keep using **Password** mode.
- Replacing the password between AgentHive and the agent. It stays.

## Where things stand today

- Each URL has an Ingress or HTTPRoute in the agent's namespace, straight to
  the agent's Service. The password (HTTP Basic) is the only check.
- The **Terminal** and **Browser** tabs go through AgentHive
  (`internal/apiserver/terminal.go`, `browser.go`): a redirect to a path with
  a signed token, bound to agent and user. Responses carry
  `Content-Security-Policy: sandbox allow-scripts`, so the page has an opaque
  origin and can't use the AgentHive session (`proxyheaders.go`).
- `tokenizedInstanceFor` checks on every request that the agent exists and
  the user may access it. An open WebSocket isn't checked again.
- Webhooks already have their own listener and Service (port 8090), apart
  from the API.
- AgentHive runs as one replica and keeps some state in memory.
- The cluster role already allows creating Ingresses and HTTPRoutes.
- No setting holds AgentHive's own public URL. Only OIDC has a redirect URL.
- A hostname used twice only gives a warning (`hostconflict.go`).

## Part 1: AgentHive sign-in on the agent's hostname (#1217)

### Setting

Each external URL gets a protection setting next to its host:

```json
{"terminal": {"tty": {"external": true, "host": "", "auth": "agenthive"}},
 "browser":  {"web": {"external": true, "auth": "password"}}}
```

- `auth` is `agenthive` or `password`. A missing value means `password`, so
  existing agents, backups, templates and API clients behave as before.
- The API returns 400 for `agenthive` on a part that doesn't support it yet,
  in auth mode `none`, or when AgentHive doesn't know its own URL.
- The value travels in backups and templates. Restoring on an install where
  it can't work keeps the value and keeps the URL closed, with a message.

### Routing

The Ingress or HTTPRoute for such a host is created in **AgentHive's
namespace** and points to a new Service, `agenthive-surfaces`.

- This works the same for both route types. An Ingress can't use a Service in
  another namespace, and a route here needs no `ReferenceGrant`.
- It uses the existing **Agent routes** settings: gateway or ingress class,
  labels, annotations. The TLS certificate for an Ingress is issued here too.
- The route has an owner reference to the AgentInstance object, which is in
  the same namespace, so Kubernetes removes it with the agent.
- Switching modes creates the new route before deleting the old one. There
  can be a short time in which both exist.
- With isolated networks, the gateway no longer needs to reach the agent for
  these parts; AgentHive's namespace is already allowed.

### Separate listener

A new port serves **only** agent hostnames. It has no API, UI or static
files, so an agent's hostname can't reach them. An unknown `Host` gets 404.

Host lookup is a security decision here, so a warning isn't enough. In
`agenthive` mode the API refuses a host that another agent uses, or that is
AgentHive's own or the webhook hostname. If two agents still claim one host,
neither is served and both show **Degraded**.

### Sign-in

1. `GET https://<agent-host>/path` without a session. The listener sets a
   short-lived state cookie on that host and redirects to
   `https://<main>/api/surface-auth/start` with the host, path and state.
2. The main URL signs the user in if needed, with the normal sign-in page. An
   API key isn't accepted here.
3. AgentHive looks up the host, checks access to the agent, and redirects to
   `https://<agent-host>/.agenthive/callback` with a one-time code. Without
   access, the user sees the same "not found" as for an unknown agent.
4. The listener checks the code and the state cookie, sets the session
   cookie, and redirects to the original path.

The code is valid for 60 seconds, once, for one host, agent, user and state
cookie. Used codes are kept in memory, which is enough for one replica. The
state cookie stops an attacker from signing someone in with the attacker's
own code. The return address is built from the host that was looked up, never
from a URL in the request. The identity provider needs no change.

Auth modes: `oidc` and `local` work as described. `proxy` works too, because
sign-in only happens on the main URL, where the proxy already is (see
[Decisions](#decisions) if that turns out wrong). `none` has
no users, so the setting is refused, and a URL that already has it is closed
rather than open.

### Session

- Cookie `__Host-agenthive-surface`: `Secure`, `HttpOnly`, `SameSite=Lax`, no
  `Domain`. Another agent's hostname can't read or overwrite it.
- It is signed and holds host, agent, part, user, role and expiry. Lifetime:
  1 hour. Opening or reloading the page renews it without a prompt while the
  main session is valid.
- Every request checks again that the agent exists, still uses this host and
  mode, and that the user has access. This is the check the tabs use.
- Open WebSockets are checked every 60 seconds and closed when access is
  gone. They also end after 12 hours.
- **Limit:** the main session is a signed cookie with no server-side record,
  so signing out there doesn't end agent-host sessions at once. They end
  within the hour; an open WebSocket can last up to 12 hours.
- In `oidc` and `proxy` mode a changed role applies at the next renewal, as
  for the tabs today.

### Requests and responses

- To the agent: remove all cookies, `Authorization` and identity headers with
  the existing `stripCallerCredentials`, then add the password. Parts that
  need their own cookies (code-server, later) keep them, except
  `__Host-agenthive-*`.
- WebSocket upgrades and anything other than GET and HEAD need an `Origin`
  equal to the agent's host. Agents' hostnames can be on the same site, so
  `SameSite` alone doesn't separate them.
- To the browser: `frame-ancestors 'none'`, no
  `Access-Control-Allow-Origin`, and no `Set-Cookie` that starts with
  `__Host-agenthive-`. The sandbox and script changes of the tabs aren't
  needed: the page has its own origin.
- `/.agenthive/` is reserved on these hosts and never forwarded.
- Sign-ins, refusals and opened connections go to the audit log, without
  codes or cookies.

### AgentHive's own URL

A new chart value `publicURL`. When it's empty, AgentHive uses the OIDC
redirect URL's origin, then the chart's `httpRoute` or `ingress` host. If
none is set, the option is unavailable in the UI, with the reason.

### Availability

These connections now depend on AgentHive. A restart or upgrade closes them,
as it does for the tabs. The terminal reconnects by itself while its session
is valid. The session in the agent isn't affected. Users who need a URL that
survives AgentHive restarts keep **Password**.

### UI

- Create and edit dialogs: **Protected by: AgentHive sign-in / Password**
  next to the host.
- Connections menu and Agents table: no username or password for a URL with
  AgentHive sign-in.

## Part 2: extension pages under AgentHive's URL (#736)

`surfaces[].proxy` in a capability definition serves that page at
`/api/instances/<id>/surfaces/<capability>/<key>/` and gives it a tab on the
agent page. It reuses the tabs' signed path and sandbox.

- **The sandbox isn't optional.** Pages always get
  `sandbox allow-scripts`, never `allow-same-origin`: on AgentHive's origin
  that would let a page an agent wrote use the viewer's session.
- **web-share fits.** Relative links work. Pages that load `/assets/...` or
  use browser storage don't; they need the external URL. The tab says so.
- **code-server probably doesn't fit.** It relies on cookies, browser storage
  and service workers, which an opaque origin blocks. Phase 4 tests this
  once. If it fails, code-server gets AgentHive sign-in on its own hostname
  instead, and no tab.
- **Tokens name the part.** Today's token is bound to the agent only, and a
  page's scripts can read their own address. A web share page could reuse its
  token for that agent's terminal. The token gets the capability and key, for
  the existing tabs too.
- **Auth mode `none`:** the path is as open as the rest of the API. The docs
  say so.

## Part 3: an IDE tab with the agent's own hostname (#1300)

Status: **trial done**. The server support is implemented in PR 1 of #1300;
the IDE tab is implemented in the paired UI PR.

The tab shows code-server in a frame, loaded from the agent's own hostname
with AgentHive sign-in. The page keeps its own origin, so it can use cookies
and browser storage, and it can't reach AgentHive's page or session.

The trial used a real agent, local accounts and Chromium:

- The terminal, editing and saving, the command palette, the service worker
  and webviews work as in a normal tab. Webviews need a certificate that the
  browser trusts, in a frame or not.
- Clipboard and full screen need the frame's `allow` attribute.
- When only the agent session has expired, sign-in repeats without a prompt.
  When both are gone, AgentHive's sign-in page shows in the frame.
- With `frame-ancestors 'self' <main URL>`, the browser refuses other
  hostnames.
- opencode's web UI loads the same way.
- Firefox, Safari and sign-in through an identity provider weren't tested.

Server behavior:

- The `surfaceUrls` entry for code-server's `ide` includes `frameOrigin` only
  when it uses AgentHive sign-in, sign-in is available without a per-URL
  issue, its host shares a registrable domain with the HTTPS main URL, and
  the IDE has an external host. The UI compares this value with its current
  origin before embedding.
- Only that IDE response and its agent-host sign-in redirects, callbacks and
  error pages allow framing. Their policy names `'self'` and the exact
  AgentHive main origin. Every other agent-host response keeps
  `frame-ancestors 'none'`; an upstream framing policy remains in force too.
- The IDE is served from its own origin. It can use its own cookies and
  browser storage, but browser same-origin rules prevent it from reading the
  AgentHive page or the viewer's AgentHive session cookie. The surface session
  cookie remains `SameSite=Lax`.
- The UI creates the frame when the IDE tab is first opened and keeps it
  mounted while the user stays on that agent's page.

## Shared parts

| Part | #1217 | #736 |
|---|---|---|
| Resolve agent, part, upstream and password | yes | yes |
| Access check per request, re-check of open WebSockets | yes | yes |
| Header cleaning | yes | yes |
| Where it's served | agent's host, own listener | main URL, signed path |
| What separates it from AgentHive | its own origin | sandbox |

The first three move out of `terminal.go` and `browser.go` into one package
that the tabs also use.

## Phasing

1. **Shared proxy (v0.10.0):** the package above, tokens per part, re-check of
   open WebSockets. No visible change.
2. **Sign-in (v0.10.0):** listener, Service, network policy, `publicURL`, host
   lookup, sign-in, session, routes in AgentHive's namespace.
3. **Terminal and browser (v0.10.0):** API, UI, OpenAPI, docs
   (`use/external-urls.md`, `admin/install.md`, `reference/security.md`),
   upgrade notes.
4. **Extension pages (v0.10.1, #736):** `surfaces[].proxy`, the web share tab,
   the code-server test.
5. **AgentHive sign-in for extension URLs (#1291):** PR 1 adds the shared
   flow for declared custom capability pages and the web share. PR 2 adds the
   code-server password check and its own hostname; AgentHive sign-in requires
   the AgentHive image v0.1.3 or later, while custom images keep Password.
   PR 3 adds sign-in for opencode's web UI; scripts using that URL should
   keep Password mode.

## Verification

- Both route types, with TLS, on a test cluster; `local` and `oidc` sign-in.
- Refused: a reused, expired or foreign code; a code without its state cookie;
  a cookie from another host; a WebSocket with another agent's `Origin`; an
  unknown host; an AgentHive API path on an agent's host.
- Remove a local user and delete an agent while a terminal is open: the
  connection closes within a minute.
- Switch a URL between the modes, delete the agent, and check that no route or
  certificate Secret is left.
- Restart AgentHive with a terminal open.
- The agent never receives an AgentHive cookie or the user's headers: check
  with a request-logging server in place of the terminal.
- `docs/release-testing.md` gets a row for each route type.

## Alternatives considered

- **One session cookie for the parent domain.** Agents control what their
  hostnames serve and would receive the cookie. Rejected.
- **Authentication at the gateway** (oauth2-proxy, or the gateway's own OIDC).
  Less code, but it depends on the gateway and doesn't know who may access
  which agent. By default, anyone who can sign in could open any terminal.
- **Routes in the agent's namespace with a `ReferenceGrant`.** Works for
  HTTPRoute only.
- **One wildcard route to AgentHive.** Fewer objects, but needs a wildcard
  certificate and doesn't cover hostnames that users type.
- **`allow-same-origin` for code-server under AgentHive's URL.** Gives a page
  the agent can influence AgentHive's own origin. Rejected.

## Decisions

Made by the maintainer on 2026-12-24:

1. **Default for new URLs in the UI:** an admin setting that starts as
   **AgentHive sign-in** on new installs and **Password** on upgraded ones.
   API requests that leave `auth` out always get `password`.
2. **Requiring AgentHive sign-in** isn't planned. Users can protect each URL
   with AgentHive sign-in or a password; an admin sets only the default for
   new URLs.
3. **`proxy` auth mode** is included in v0.10.0 if possible. If it needs more
   than the shared flow, it moves to its own issue and doesn't hold up `oidc`
   and `local`; the setting is then refused in `proxy` mode.
4. **Session limits:** 1 hour for the cookie, 12 hours for an open WebSocket,
   60 seconds between access checks. The sign-out limit is accepted and goes
   into the user docs.
5. **code-server:** if it fails in the sandbox, it gets no tab under
   AgentHive's URL, and later gets AgentHive sign-in on its own hostname.
