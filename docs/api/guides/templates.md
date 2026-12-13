# Agent templates

Templates save an agent's create settings for reuse. A template stores references to credentials, repositories, skills, and other catalog entries; it never stores credential values. Agents created from templates are snapshots and record the template name for display.

## List templates

`GET /api/templates` returns templates owned by the caller and shared templates. Admins see all templates and can filter by owner subject:

```sh
curl -b "$COOKIE" 'https://agenthive.example.com/api/templates'
curl -b "$COOKIE" 'https://agenthive.example.com/api/templates?owner=local%3Aalice'
```

Each template response includes `builtIn` (true for AgentHive's seeded templates), `edited` (true when an admin changed a built-in template from its default), `hidden` (true when an admin hid it), and `newerBuiltInAvailable` (true when an upgrade provided a newer default for an edited built-in template). Only admins get hidden templates in the list.

## Create a template

`POST /api/templates` accepts a display name, optional description, optional parameter definitions, and an `instance` object containing the same fields as `POST /api/instances` except `name`. Unknown fields and a `name` inside `instance` are rejected. Only admins can set `shared` to `true`.

Templates reject passwords, explicit hostnames, and name-based credential or saved-config references; use credential and saved-config IDs instead. Save as template removes passwords, explicit hostnames, and display-only name-based references from the stored agent configuration.

```json
{
  "name": "Review a repository",
  "description": "A task agent with a fixed review setup",
  "instance": {
    "agentType": "claude",
    "mode": "task",
    "taskInstructions": "Review the supplied repository and report findings."
  },
  "parameters": [
    {"field": "repos", "required": true, "allowed": [{"url": "git@github.com:example/project.git", "branch": "main"}]}
  ]
}
```

The supported parameter fields are `taskInstructions`, `repos`, `tags`, `credentials`, and `llmGateway`. Task-mode templates need fixed task instructions or a required `taskInstructions` parameter. A repository parameter may omit `allowed` to accept any SSH URL, or list allowed URL and branch pairs.

### Credential needs

A `credentials` parameter declares what credentials the deployer must supply. It contains a `needs` array (up to ten items), where each need has:

- `id`: a short identifier (`^[a-z0-9][a-z0-9-]*$`, max 40 characters)
- `label`: what the deployer sees (max 80 characters)
- `kind`: `env`, `file`, `ssh`, or `registry`
- `anyKeys`: for `env` needs, accepted environment variable names (max 20, each max 253 characters)
- `envVar`: for `file` needs, the environment variable name the file credential must use (max 253 characters)
- `required`: whether the need must be filled (default `false`)
- `help`: optional guidance text (max 300 characters)

```json
{
  "name": "Developer",
  "instance": {"agentType": "opencode", "mode": "persistent"},
  "parameters": [
    {"field": "repos"},
    {"field": "credentials", "needs": [
      {"id": "git", "label": "SSH key for the repository", "kind": "ssh"},
      {"id": "model", "label": "Model API key", "kind": "env", "anyKeys": ["LLM_API_KEY", "ANTHROPIC_API_KEY"], "help": "Use an LLM gateway or log in from the terminal."}
    ]},
    {"field": "llmGateway"}
  ]
}
```

An `llmGateway` parameter (with no additional fields) lets the deployer pick an admin-saved LLM gateway endpoint.

## Read, update, and delete

Use `GET /api/templates/{id}`, `PUT /api/templates/{id}`, and `DELETE /api/templates/{id}` with the stable ID returned by the API. A caller can read shared templates. Owners manage their personal templates; admins manage shared templates. Template names are unique for each owner.

Changes to a template do not change agents that were already created. Deleting a template named in an orchestrator allowlist returns 409 while the reference remains. Built-in templates cannot be deleted; use the hide endpoint instead.

### Reset a built-in template

`POST /api/templates/{id}/reset` restores a built-in template's description, setup, and open fields to the current default. Hidden status is preserved. Requires admin. Returns 400 for non-built-in templates, 403 for non-admins.

```sh
curl -sS -X POST "$AH/api/templates/<template-id>/reset" \
  -H "Authorization: Bearer $AH_TOKEN"
```

### Hide or show a built-in template

`PUT /api/templates/{id}/hidden` sets the template's visibility. Requires admin.

```sh
curl -sS -X PUT "$AH/api/templates/<template-id>/hidden" \
  -H "Authorization: Bearer $AH_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"hidden": true}'
```

Returns 400 for non-built-in templates, 403 for non-admins, and 409 when hiding a template that an orchestrator is allowed to use.

## Create an agent from a template

Use the stable template ID to avoid ambiguity when multiple shared templates have the same name. The caller's own template takes precedence over shared templates when looking up by name. Only `name`, `template` (or `templateId`) and `parameters` are accepted in template mode; use a normal create request to customize other fields.

```sh
curl -sS -X POST "$AH/api/instances" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"review-worker","templateId":"<template-id>","parameters":{"taskInstructions":"Review the latest changes","repos":[{"url":"git@github.com:example/project.git","ref":"main"}],"tags":["team:review"]}}'
```

### Open credentials in the deploy request

When a template has a `credentials` parameter, the deploy request supplies `parameters.credentials` as an object mapping need IDs to credential IDs:

```sh
curl -sS -X POST "$AH/api/instances" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"dev-agent","templateId":"<template-id>","parameters":{"repos":[{"url":"git@github.com:example/app.git"}],"credentials":{"git":"<ssh-credential-id>","model":"<env-credential-id>"}}}'
```

The server validates each selected credential:

- The need ID must exist in the template's `needs` array, or the server returns 400 with `unknown credential need "..."`.
- The credential must be accessible to the caller, or 400 with `credential need "..." requires a credential you can use`.
- The credential kind must match the need's `kind`, or 400 with `credential for need "..." must be kind <kind>`.
- For `env` needs, the credential must contain at least one of the need's `anyKeys`, or 400 with `credential for need "..." must contain at least one required key`.
- For `file` needs, the credential's environment variable must match the need's `envVar`, or 400 with `credential for need "..." must use environment variable <name>`.
- Required needs that are not supplied return 400 with `required credential "..." is missing`.

### Open LLM gateway in the deploy request

When a template has an `llmGateway` parameter, the deploy request supplies `parameters.llmGateway` as the saved endpoint's name:

```json
{
  "name": "dev-agent",
  "templateId": "<template-id>",
  "parameters": {
    "credentials": {"model": "<env-credential-id>"},
    "llmGateway": "team-gateway"
  }
}
```

The server looks up the endpoint by name. If not found, it returns 400 with `LLM gateway "..." was not found; available endpoints: ...` listing the available endpoint names. For opencode agents, the gateway is also set as the default model.

The same body can be sent to `POST /api/instances/check`. An orchestrator whose `agenthive-access` setting uses `children.source: "templates"` can use only IDs in `children.templates`; template names resolve as usual, then must match that allowlist. Other create fields return 403. The instance key can list and read only allowed templates; credential, repository, custom-skill, and saved-config listing routes return 403. Task rounds on a child created this way cannot add repositories; the child uses the repositories in its template. `continueTask`, `handoff`, `workdir`, and `timeoutSeconds` remain available. Required parameters must be supplied. Optional parameters use the template's value. Repository parameters accept SSH URLs; a template may restrict the allowed URLs and pin a branch. The template's SSH credential remains fixed. The deployer still needs access to every referenced credential and repository, and normal create permissions and limits apply.

## Save an agent as a template

The server builds the template from the agent's stored settings. Passwords, explicit hostnames, the instance name, and child lineage are omitted. A saved-config reference is kept only for a personal template. Only admins may create a shared template.

Settings left at their defaults aren't pinned, so agents created later get the defaults current at that time.

```sh
curl -sS -X POST "$AH/api/instances/<instance-id>/save-as-template" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"review-worker","description":"Worker for repository reviews"}'
```
