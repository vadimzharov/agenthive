# AGENTS.md

Instructions for Claude Code (and other coding agents) working in this repo.
See `README.md` for the full architecture, chart layout, and deployment
docs -- this file is the short version: how to build, verify, and ship a
change here without breaking the live deployment.

## What this is

AgentHive is a control plane for running coding-agent instances (opencode,
Claude Code, Codex CLI) as per-tenant Helm releases in Kubernetes, each in
its own isolated namespace. `cmd/agenthive` is the Go binary (REST API +
static admin UI); `charts/agenthive-instance` is the per-tenant chart it
installs; `charts/agenthive` is the chart that deploys AgentHive itself.

## Build and check before calling anything done

Go side:

```sh
go build ./... && go vet ./... && gofmt -l .
```

Frontend (`web/`) -- if there's no local Node, build inside a container
exactly like the Dockerfile's own build stage does:

```sh
cd web && docker run --rm -v "$PWD":/app -w /app node:20-alpine sh -c "npm install && npm run build"
```

Neither of these alone proves a change works -- see "Verify live" below.

## Verify live, not just template/lint

`helm lint`/`helm template` only prove a chart parses; they don't catch a
`nil` value reaching a template function (`nindent` on an unset
`.content`, for instance) or a capability silently failing to render into
the pod it's supposed to. Before calling a change done:

1. Run the real binary against a real cluster: `KUBECONFIG=<path> go run
   ./cmd/agenthive`, binds `:8080`. See `README.md`'s "Running locally"
   for `AGENTHIVE_NAMESPACE`/`WEB_DIR` details.
2. Drive it -- create/edit/delete a real instance through the actual API
   or UI, not just a dry-run. For UI changes, a headless browser (e.g.
   Playwright in Docker, same pattern as the Node build above) against
   the locally-running server is the way to actually see it render and
   catch console errors.
3. Clean up anything you created (`DELETE /api/instances/<name>?confirm=true`,
   then confirm the namespace is actually gone) before finishing.

A change that only passed `go vet`/`helm lint` has not been verified.

## Never round-trip secrets

Passwords and credential values (SSH keys, env secrets) are write-only
from the admin's perspective -- the UI never displays one back after
creation, and this codebase shouldn't either. Don't add a code path that
reads a stored secret value just to log it, echo it in a response, or
pipe it somewhere for convenience.

## Versioning

Image tags default to a patch bump (`vX.Y.Z` -> `vX.Y.Z+1`) for ordinary
changes. Ask before a minor/major bump.

## Before committing

Don't run `git commit`/`git push` unless explicitly asked to. Review
`git status`/`git diff` for anything secret-shaped before staging.
