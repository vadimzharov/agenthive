# Agent templates

Templates save an agent's create settings for reuse. A template stores references to credentials, repositories, skills, and other catalog entries; it never stores credential values. Creating an agent from a template is not available yet.

## List templates

`GET /api/templates` returns templates owned by the caller and shared templates. Admins see all templates and can filter by owner subject:

```sh
curl -b "$COOKIE" 'https://agenthive.example.com/api/templates'
curl -b "$COOKIE" 'https://agenthive.example.com/api/templates?owner=local%3Aalice'
```

## Create a template

`POST /api/templates` accepts a display name, optional description, optional parameter definitions, and an `instance` object containing the same fields as `POST /api/instances` except `name`. Unknown fields and a `name` inside `instance` are rejected. Only admins can set `shared` to `true`.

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

Changes to a template do not change agents that were already created. Templates cannot be deployed through this API yet; that flow is tracked separately.
