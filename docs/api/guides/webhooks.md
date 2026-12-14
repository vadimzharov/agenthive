# Webhook definitions

The webhook API manages saved definitions that can later start agent work from an external event. This release provides definition management and a dry-run endpoint; event delivery is planned for #965.

## Authentication and access

Use a session cookie or a personal API key in local, proxy, or OIDC authentication mode. Personal keys need write access for create, update, delete, secret rotation, and tests. Read-only keys can list and read definitions. `auth.mode=none` returns `404` for these routes. Instance-scoped keys cannot use webhook routes.

Owners can manage their own definitions. Administrators can list and read every definition, disable or delete another owner's definition, but cannot change its configuration, rotate its secret, or run its test. An administrator's update to another owner's definition must change only `enabled`.

## Create a definition

`POST /api/webhooks` accepts a JSON `AgentWebhookRequest`. The required fields are `name`, `enabled`, `auth`, `prompt`, and `target`. Names use lowercase letters, digits, and dashes. A target selects either an existing agent or a task template. Template targets can set `parameters`, `maxRunning` (1–10, default 3), `timeoutSeconds` (60–86400, default 3600), and `deleteFinishedAfter` (1h–30d, default 24h). Agent targets can set `timeoutSeconds` (60–86400, default 3600).

Authentication types are `token`, `hmac-sha256`, and `standard-webhooks`. Token and HMAC definitions require a header name. HMAC supports `hex` (default) or `base64` encoding. Supply `secret` to use a chosen secret, or set `generateSecret` to have AgentHive create one. The generated value is included once in that create response. A supplied secret is never returned. The response includes `hasSecret` so a client can show whether one is configured.

```sh
curl -X POST "$AGENTHIVE_URL/api/webhooks" \
  -H "Authorization: Bearer $AGENTHIVE_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"name":"issue-review","enabled":true,"auth":{"type":"token","header":"X-Webhook-Token"},"prompt":"Review issue #{{number}}","variables":{"number":{"path":"issue.number","type":"number"}},"target":{"agent":{"id":"AGENT_ID"}},"generateSecret":true}'
```

Definitions may include up to 100 filters and 20 variables. Each filter selects exactly one header or JSON body `path`, then exactly one non-empty `in` or `notIn` list. Use paths such as `issue.user.login`; `[*]` is supported in filters for arrays, but not in variable paths. All filters must match. A definition without an author-related filter returns a warning because matching events from any sender can start work.

Variables are inserted into `prompt` using `{{name}}` placeholders. Their types are `number` (a non-negative whole number), `choice` (one of the configured `values`), or `pattern` (a configured regular expression and a restricted safe character set). A missing value can use a validated `default`. Every placeholder must name a declared variable.

## Manage and test definitions

| Method and path | Purpose |
|---|---|
| `GET /api/webhooks` | List visible summaries. |
| `GET /api/webhooks/{id}` | Read one visible summary. |
| `PUT /api/webhooks/{id}` | Replace the configuration; optionally replace its secret. |
| `DELETE /api/webhooks/{id}` | Delete the definition and its secret. |
| `POST /api/webhooks/{id}/rotate-secret` | Replace a secret with a supplied or generated value. |
| `POST /api/webhooks/{id}/test` | Evaluate filters and render a sample prompt without starting work. |

Create and update return the definition summary. A generated secret is included only in the response that generated it. Secret rotation also returns a generated secret once when `generateSecret` is true. Pasted values are write-only. `GET` and list responses never contain a secret value.

The test request has `headers` and a sample JSON object in `payload`. It returns whether all filters matched, per-filter outcomes, resolved values, and the rendered prompt. It does not change delivery history or counters. Malformed JSON or a non-object payload returns `400`; missing or invalid variable values return `422`. The test endpoint does not verify the configured authentication secret.

Name collisions and the limit of 20 definitions per owner return `409`. Invalid definitions and invalid target settings return `422`. A caller who cannot access a definition receives `404`; an administrator attempting a forbidden change to another owner's definition receives `403`.

See the [interactive API reference](../index.md) for complete request schemas and responses. The API audit log records webhook actions with the definition ID, actor, status, and reason; it excludes request bodies, headers, and secret values.
