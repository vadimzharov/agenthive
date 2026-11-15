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
If you've been asked to *install* AgentHive on a cluster (not change this
code), follow `agentic-install.md` instead of this file.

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

## Gotchas learned the hard way

- **Marker interfaces need an actual method.** `SkillProvider` (in
  `internal/instances/capabilities.go`) is used via a type assertion
  (`cap.(SkillProvider)`) to decide which capabilities render skill
  ConfigMaps. If you add a capability interface that only embeds another
  interface with no new methods, a type assertion against it matches
  *every* capability, not just the ones that implement it -- it already
  caused a live Helm template crash (`skill-configmaps.yaml`: `invalid
  value; expected string`) because non-skill capabilities matched too.
  Give marker interfaces an unexported marker method
  (`isSkillProvider()`) and implement it only on the types that should
  actually match.
- **A plain `:=` can shadow a named return inside a `defer`.** Go lets a
  bare `x, err := foo()` (not an `if`-statement initializer) in the same
  block as a later `defer func() { if err != nil {...} }()` silently
  shadow the function's named return `err`. The deferred cleanup then
  always sees a stale/nil value and never fires, even though the code
  reads correctly. This broke the sandbox-namespace rollback in
  `provisioner.go` for a while -- it looked right and compiled clean, but
  only live reproduction (trigger the real failure path, watch whether
  the rollback actually runs) caught it. When writing a `defer`-based
  rollback/cleanup against a named return, double-check every `:=` in
  that function for accidental shadowing.
- **BuildKit auth is resolved by the daemon, not the client.** `buildctl`
  has no client-side credential forwarding like `docker buildx` does --
  registry push/pull auth must be mounted onto the `buildkitd` container
  itself (`$DOCKER_CONFIG/config.json`), not just the agent/client
  container. If you add registry-credential plumbing, check it reaches
  `buildkitd-deployment.yaml`, not only `statefulset.yaml`/
  `task-job.yaml` -- it's easy to wire a value through the chart, see it
  land in the right Secret, and still have pushes fail because the
  daemon never saw it.
- **Toolbox images need `TERMINFO_DIRS` set explicitly.** `agent-tools`
  copies its root into a prefixed path (`/opt/agent-tools/root/...`), so
  ncurses's compiled-in default search paths never find its terminfo
  database even though `ncurses-terminfo` is installed. `tmux`/`ttyd`
  fail outright ("can't find terminfo database") unless `TERMINFO_DIRS`
  is set to the prefixed location in the pod env.
- **A dialog shouldn't close before a fast, knowable failure comes
  back.** `InstanceDialog` calls `POST /api/instances/check`
  (`Provisioner.CheckCreateAvailable`) before closing itself on Create --
  this precheck exists because name-collision/namespace-collision errors
  used to only surface after the dialog had already closed and the typed
  form state was lost. If you add a new synchronous pre-flight
  validation, extend this precheck rather than letting it surface only
  after the real (slow) `Create` call.

## Versioning

Image tags default to a patch bump (`vX.Y.Z` -> `vX.Y.Z+1`) for ordinary
changes. Ask before a minor/major bump.

Within one deployment/verification loop -- e.g. fixing something found
while testing a change live before it's merged -- don't bump the real
patch number again for each follow-up fix. Append `-patchN` to the
current tag instead (`vX.Y.Z` -> `vX.Y.Z-patch1` -> `vX.Y.Z-patch2`, ...),
and only move to a real `vX.Y.Z+1` bump for the next distinct change or
issue.

## Working on a GitHub issue

Don't commit straight to `main` for issue work. Per issue:

1. Create a branch off `main` (e.g. `issue-<n>-short-description`).
2. Commit the change there, build/verify live per the sections above.
3. Push the branch and open a PR with `gh pr create` that references the
   issue (`Closes #<n>` in the body, so merging closes it automatically
   -- don't also run `gh issue close` separately once that's in place).
4. Merge the PR (ask first if it's not obvious the user wants it merged
   immediately rather than reviewed first).

Only commit directly to `main` with no branch/PR when the user explicitly
asks for that instead.

## Before committing

Don't run `git commit`/`git push` unless explicitly asked to. Review
`git status`/`git diff` for anything secret-shaped before staging.
