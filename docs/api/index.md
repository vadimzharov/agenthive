# API reference

The interactive OpenAPI reference covers the documented routes, request and response schemas, status codes, access levels, and read-only API-key policy.

[Open the interactive API reference](reference/)

On an AgentHive installation, the viewer loads `/api/openapi.json` from the same origin. In local auth mode, it can use the current session cookie or a bearer API key entered for a request. In `auth.mode=none`, anyone who can reach the API has full admin access. Proxy mode remains gated by the configured trusted proxy. The static GitHub Pages profile has request execution and authentication controls disabled.

Use the API guides for client conventions, authentication, instance workflows, tasks, scripting, and interactive surfaces:

- [Getting started](guides/getting-started.md)
- [Conventions](guides/conventions.md)
- [Working with agents](guides/working-with-agents.md)
- [Tasks](guides/tasks.md)
- [Scripting example](guides/scripting-example.md)
- [Terminal, browser, shell and logs](guides/terminal-browser-shell-logs.md)
- [Administration API](guides/administration-api.md)
- [Webhook definitions](guides/webhooks.md)

You can also drive AgentHive from a coding agent on your own machine with a
personal API key. See the [local coding agent guide](../use/local-coding-agent.md).
