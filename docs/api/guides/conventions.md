# Conventions

This page gives API clients a safe starting point. The
[interactive API reference](../index.md) remains the source for every route, field,
response, and authorization rule.

## Base URL and authentication

Set `AH` to the AgentHive URL provided by your administrator. This example
uses a reserved example domain:

```sh
export AH=https://agenthive.example.com
```

Authentication depends on the configured mode:

- `none`: requests have admin access. Anyone who can reach the service can
  administer it; omit the Authorization header.
- `local`: sign in through the UI or use a session cookie. API keys use
  `Authorization: Bearer $AH_TOKEN` and are available in local, OIDC and
  proxy modes. Create a personal key while signed in; its value is shown once. Store
  it securely and supply it through a secret manager or secure shell
  mechanism, not in a command containing the literal key.
- `proxy`: the trusted proxy supplies the caller identity. Follow the
  identity path configured by the administrator; a separate API client must
  use that path. Do not invent identity headers.

Use an API key only when its owner and scope are appropriate. A `full` key has
the owner's rights. A `read-only` key is limited to explicitly allowlisted
GET routes; it cannot call create or preflight routes. Sensitive streams and
surfaces, including task output and logs, terminal, browser, shell, and
password routes, require their route-specific authorization and are not
available merely because a key is read-only. See [API keys in the reference](../index.md).

Never put credentials in URLs, source control, or shared shell history. API
responses do not return saved SSH, environment, or registry credential values.

### Instance-scoped API keys

An **instance key** is issued to an agent with the **AgentHive access**
capability. The chart supplies it inside that agent as a file at
`/etc/agenthive/access/api-key`, which the `ah` CLI reads automatically.
Inside an agent pod, `ah` reads the instance key from
`/etc/agenthive/access/api-key`. `AGENTHIVE_API_KEY` remains available for
local clients. It is for calls from the agent to
its own AgentHive control plane. It uses `Authorization: Bearer <key>` over
HTTPS, with `AGENTHIVE_URL` and `AGENTHIVE_CA_FILE` for the URL and CA
certificate.
Unlike personal keys, it has the `instance` scope, does not expire, and is
revoked when the capability is disabled or the agent is removed. Owners can
rotate it from the agent page. The key's value is never returned by the
metadata or rotation routes.

The key can read its own agent and manage only children linked to it. It
cannot manage its parent, siblings, or unrelated agents, or use owner-only
routes. It can list resources visible to the owner so it can attach them to
children. See the [scope-filtered OpenAPI reference](../index.md) served by
the same AgentHive installation; it contains only routes allowed to this
key.

## Requests and errors

Send JSON with `Content-Type: application/json` for requests that have a body.
The server rejects unknown JSON fields with `400 Bad Request`. Error bodies
have this shape:

```json
{"error":"validation message"}
```

For example, create preflight is `POST /api/instances/check` and accepts the
same body as create. It runs fast checks without changing the cluster:

```sh
curl -sS -X POST "$AH/api/instances/check" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"demo-agent","agentType":"claude"}'
```

This preflight requires a full API key; a read-only key cannot call it. With
`auth.mode=none`, omit the Authorization header. With proxy authentication,
call the route through the configured proxy identity path. Preflight success
is `200 OK`; it does not create the instance. A create at
`POST /api/instances` normally returns `202 Accepted` with a request ID while
the controller applies it. Poll the instance until that request is observed.
Adding `?wait=true` waits for the apply and returns `201 Created` on success.
If the instance record was created but provisioning failed afterward, it
returns `504 Gateway Timeout` (for timeouts) or `500 Internal Server Error`
with a `CreatePendingError` body that includes the instance object.
See instance create operation in the [API reference](../index.md).

## Instance identifiers

Instance API routes use the generated instance ID, not its display name. Find
an ID by listing instances or filtering by name, then use the ID in routes
such as `GET /api/instances/{id}`. Name-based instance paths remain as a
deprecated compatibility alias and return deprecation headers; update clients
to use IDs. Non-admin users see and change only their own instances; an
unowned or another user's instance is indistinguishable from a missing one.

## Request field compatibility

Use the current field names and shapes shown in the reference. Some explicitly
documented legacy aliases remain accepted for compatibility. For example,
`litellmBaseUrl` and `litellmModels` remain accepted aliases for the LLM
gateway fields, and the newer `llmBaseUrl`/`llmModels` take precedence when
both are supplied. Name-based credential fields and `repoUrl`/`repoRef` are
also documented legacy inputs; prefer stable credential IDs and `repos`.

The former flat capability fields are rejected as unknown fields. Send
capabilities in the `capabilities` map, keyed by capability ID. Do not infer
that fields accepted by older releases or stored in a Kubernetes CR are valid
REST request fields. See capability and instance schemas in the [API reference](../index.md).

## Replacement and polling

Settings and list `PUT` operations replace the full object or list. Read the
current value, apply the intended changes, and send the complete replacement.
Instance create and update can be asynchronous: use the returned `requestId`
and poll the instance until `observedRequestId` matches. Check `applyError` to
see whether the accepted change applied successfully. Deletion removes the
instance, so it does not use that generic polling loop: use `DELETE` with
`?confirm=true&wait=true` to wait for completion (`204 No Content`), or, for
an asynchronous delete, check until `GET /api/instances/{id}` returns `404`.
Deletion requires a full key (or the applicable session/proxy identity).

The [interactive API reference](../index.md) documents route-specific status codes,
ownership, API-key scope, and write-only secret behavior.

## JSON arrays

Array fields may be `null` instead of `[]` when empty. Treat both values as
an empty collection.

Name-addressed legacy routes may return `Deprecation: @<unix-seconds>` and
`Link: </api/.../{id}>; rel="successor-version"` headers. Follow the link
and use the ID route for later requests. These headers are added when the
resolver matches a legacy name alias (`internal/apiserver/resolver.go`).
