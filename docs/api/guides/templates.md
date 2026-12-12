# Agent templates

Templates save an agent's create settings for reuse. A template stores references to credentials, repositories, skills, and other catalog entries; it never stores credential values. Agents created from templates are snapshots and record the template name for display.

## List templates

`GET /api/templates` returns templates owned by the caller and shared templates. Admins see all templates and can filter by owner subject:

```sh
curl -b "$COOKIE" 'https://agenthive.example.com/api/templates'
curl -b "$COOKIE" 'https://agenthive.example.com/api/templates?owner=local%3Aalice'
```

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

The supported parameter fields are `taskInstructions`, `repos`, and `tags`. Task-mode templates need fixed task instructions or a required `taskInstructions` parameter. A repository parameter may omit `allowed` to accept any SSH URL, or list allowed URL and branch pairs.

## Read, update, and delete

Use `GET /api/templates/{id}`, `PUT /api/templates/{id}`, and `DELETE /api/templates/{id}` with the stable ID returned by the API. A caller can read shared templates. Owners manage their personal templates; admins manage shared templates. Template names are unique for each owner.

Changes to a template do not change agents that were already created. Deleting a template named in an orchestrator allowlist returns 409 while the reference remains.

## Create an agent from a template

Use the stable template ID to avoid ambiguity when multiple shared templates have the same name. The caller's own template takes precedence over shared templates when looking up by name. Only `name`, `template` (or `templateId`) and `parameters` are accepted in template mode; use a normal create request to customize other fields.

```sh
curl -sS -X POST "$AH/api/instances" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"review-worker","templateId":"<template-id>","parameters":{"taskInstructions":"Review the latest changes","repos":[{"url":"git@github.com:example/project.git","ref":"main"}],"tags":["team:review"]}}'
```

The same body can be sent to `POST /api/instances/check`. An orchestrator whose `agenthive-access` setting uses `children.source: "templates"` can use only IDs in `children.templates`; template names resolve as usual, then must match that allowlist. Other create fields return 403. The instance key can list and read only allowed templates; credential, repository, custom-skill, and saved-config listing routes return 403. Task rounds on a child created this way cannot add repositories; the child uses the repositories in its template. `continueTask`, `handoff`, `workdir`, and `timeoutSeconds` remain available. Required parameters must be supplied. Optional parameters use the template's value. Repository parameters accept SSH URLs; a template may restrict the allowed URLs and pin a branch. The template's SSH credential remains fixed. The deployer still needs access to every referenced credential and repository, and normal create permissions and limits apply.

## Save an agent as a template

The server builds the template from the agent's stored settings. Passwords, explicit hostnames, the instance name, and child lineage are omitted. A saved-config reference is kept only for a personal template. Only admins may create a shared template.

Settings left at their defaults aren't pinned, so agents created later get the defaults current at that time.

```sh
curl -sS -X POST "$AH/api/instances/<instance-id>/save-as-template" \
  -H "Authorization: Bearer $AH_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"review-worker","description":"Worker for repository reviews"}'
```
