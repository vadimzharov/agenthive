# Webhook definitions

The webhook API manages saved definitions and receives signed events that start work on a persistent agent.

## Authentication and access

Use a session cookie or a personal API key in local, proxy, or OIDC authentication mode. Personal keys need write access for create, update, delete, secret rotation, and tests. Read-only keys can list and read definitions. `auth.mode=none` returns `404` for these routes. Instance-scoped keys cannot use webhook routes.

Owners can manage their own definitions. Administrators can list and read every definition, disable or delete another owner's definition, but cannot change its configuration, rotate its secret, or run its test. An administrator's update to another owner's definition must change only `enabled`.

## Create a definition

`POST /api/webhooks` accepts a JSON `AgentWebhookRequest`. The required fields are `name`, `enabled`, `auth`, `prompt`, and `target`. Names use lowercase letters, digits, and dashes. A target selects either an existing agent or a task template. Template targets can set `parameters`, `maxRunning` (1–10, default 3), `timeoutSeconds` (60–86400, default 3600), and `deleteFinishedAfter` (1h–30d, default 24h). Agent targets can set `timeoutSeconds` (60–86400, default 3600).

**Template targets create one task agent per accepted delivery.** The referenced template is read again for every delivery, so edits affect later agents. It must use task mode, leave `taskInstructions` open, and cannot retain volumes. When the webhook supplies repositories, the template must leave `repos` open and its allowed list is enforced. Other declared open fields use the fixed values in `target.template.parameters`. The new agent belongs to the webhook owner and goes through the same permission, credential and create checks as an agent created directly from that template.

`maxRunning` counts agents until their task is finished, including while they provision. A failed provisioning attempt frees its slot once AgentHive marks the task failed. At capacity, delivery returns `503`; it does not wait for a slot. `timeoutSeconds` sets the task Job's active deadline from Job creation. The webhook history records the new agent ID. `deleteFinishedAfter` controls retention from task completion; deletion protection keeps an agent past that deadline. The API's instance response includes `webhookId` for agents created this way. The timeout and cleanup metadata are internal and are not accepted by `POST /api/instances`.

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

`GET /api/webhooks/{id}` includes a `status` object with recent delivery
history, ignored deliveries, start and authentication-failure counters, the
last authentication-failure time, duplicate-key hashes, and start times.
History and ignored entries are bounded. Duplicate keys are returned only as
short hashes; raw delivery keys, request bodies, signatures, and secrets are
never returned.

Name collisions and the limit of 20 definitions per owner return `409`. Invalid definitions and invalid target settings return `422`. A caller who cannot access a definition receives `404`; an administrator attempting a forbidden change to another owner's definition receives `403`.

See the [interactive API reference](../index.md) for complete request schemas and responses. The API audit log records webhook actions with the definition ID, actor, status, and reason; it excludes request bodies, headers, and secret values.

## Deliver an event

Send the exact JSON bytes that you sign to `POST /hooks/{id}` with
`Content-Type: application/json`. The URL contains the webhook ID, never its
secret. The receiver verifies the raw body before parsing it. Requests are
limited to 1 MiB and must finish reading within 10 seconds. In `auth.mode=none`,
the endpoint returns `404`.

The response is `202` with `result: started` and agent/task IDs when queued;
`200` with `result: ignored` when filters do not match; or `200` with
`result: duplicate` and the first task IDs for a duplicate. Failures use
`400` for invalid JSON, `401` for missing/invalid credentials, `403` for a
disabled definition, `408` for a body read timeout, `413` for an oversized
body, `415` for another content type, `422` for invalid variables, `429` for
the hourly limit, `409` when the owner's current rights or target changed,
and `503` when the target cannot accept work.

Each example is a complete shell script. Replace the three placeholder
values with the saved endpoint URL, webhook ID, and secret. The body file
contains the exact bytes that are signed and sent.

For `hmac-sha256` with hex encoding and no prefix:

```sh
URL='https://agenthive.example'
ID='webhook-id'
SECRET='saved-secret'
printf '%s' '{"issue":{"number":42}}' > body.json
SIG=$(openssl dgst -sha256 -hmac "$SECRET" body.json | awk '{print $2}')
curl -X POST "$URL/hooks/$ID" -H 'Content-Type: application/json' \
  -H "X-Webhook-Signature: $SIG" --data-binary @body.json
```

For `token`, configure the definition header as `X-Webhook-Token` and its
prefix as `Bearer ` (or leave the prefix empty):

```sh
URL='https://agenthive.example'
ID='webhook-id'
SECRET='saved-secret'
printf '%s' '{"issue":{"number":42}}' > body.json
curl -X POST "$URL/hooks/$ID" -H 'Content-Type: application/json' \
  -H "X-Webhook-Token: Bearer $SECRET" --data-binary @body.json
```

For `standard-webhooks`, the secret is `whsec_` followed by base64. The
signature covers `webhook-id.timestamp.rawBody`, and the timestamp must be
within five minutes:

```sh
URL='https://agenthive.example'
ID='webhook-id'
SECRET='whsec_saved-base64-secret'
printf '%s' '{"issue":{"number":42}}' > body.json
WH_ID=$(openssl rand -hex 16)
TS=$(date +%s)
KEY_HEX=$(printf '%s' "${SECRET#whsec_}" | openssl base64 -d -A | od -An -tx1 | tr -d ' \n')
SIG=$({ printf '%s.%s.' "$WH_ID" "$TS"; cat body.json; } | \
  openssl dgst -sha256 -mac HMAC -macopt hexkey:"$KEY_HEX" -binary | openssl base64 -A)
curl -X POST "$URL/hooks/$ID" -H 'Content-Type: application/json' \
  -H "webhook-id: $WH_ID" -H "webhook-timestamp: $TS" \
  -H "webhook-signature: v1,$SIG" --data-binary @body.json
```

Delivery history contains safe outcomes, validated variable values, and task
links. It never stores the request body, signature, duplicate key, or secret.
Only started deliveries count toward duplicate suppression and `maxPerHour`.

An owner quota rejection for a template delivery also returns `503`. The
quota reason is included in the webhook delivery history.
