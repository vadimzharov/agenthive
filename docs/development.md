# Development

How to run AgentHive from source and where things live. The rules for
changing this repo (build checks, verifying on the dev cluster, image tags,
the issue and PR workflow) are in [`AGENTS.md`](../AGENTS.md); releases are in
[`RELEASING.md`](../RELEASING.md).

## Repo layout

```
cmd/agenthive/        main() -- wires everything together
internal/apiserver/       REST API + static file serving
internal/instances/       domain logic: Provisioner, Store, validation
internal/helmutil/        Helm SDK wrapper (install/upgrade/uninstall)
internal/k8sutil/         Kubernetes client construction
web/                      admin UI -- React + Vite + Tailwind + Radix ("shadcn/ui"-style), built to web/dist and served at "/"
charts/agenthive-instance/ the per-tenant chart AgentHive installs
charts/agenthive/     the chart that deploys AgentHive itself
agents/agent-tools/       shared toolbox image (kubectl/helm/git/the Claude+Codex CLIs/tini/su-exec/...) copied into every instance by an init container
agents/claude/            legacy, from-scratch Claude Code agent image -- still works if pointed at deliberately, superseded by agent-tools + the vendor node:22-alpine image
Dockerfile                builds the AgentHive image
```

## Running locally

Build the UI once (needs Node; or run the equivalent inside a `node:20-alpine`
container if you don't have Node locally, same as `Dockerfile`'s build stage
does):

```sh
cd web && npm install && npm run build && cd ..
```

Then, against whatever cluster your kubeconfig currently points at:

```sh
go run ./cmd/agenthive
```

This binds `:8080`, reads `web/dist` from the repo for the UI (`WEB_DIR` env
var if you want to point elsewhere), and uses an `AGENTHIVE_NAMESPACE` of
`agenthive` for its own store (create that namespace first, or
point it at one you already have access to:
`AGENTHIVE_NAMESPACE=default go run ./cmd/agenthive`).

Iterating on the UI itself is faster with Vite's own dev server
(`cd web && npm run dev`), which proxies `/api/*` to a `go run
./cmd/agenthive` already running on `:8080` -- see `web/vite.config.js`
if you add a proxy block there; it isn't configured yet since this hasn't
come up in practice.

The ServiceAccount your kubeconfig's current context uses needs roughly the
permissions in `charts/agenthive/templates/clusterrole.yaml` -- for a
local dev cluster you fully control, cluster-admin is the path of least
resistance; don't do that against a shared cluster.

## Frontend

`web/` is a React + Vite + Tailwind app, styled in the shadcn/ui convention
(hand-authored components over Radix UI primitives, under
`web/src/components/ui/` -- not the shadcn CLI, which needs an interactive
init flow this repo doesn't use). It calls the plain JSON `/api/*` endpoints
(see [api.md](api.md)), plus one WebSocket endpoint (`/api/instances/{name}/shell`, see
[Raw container shell](architecture.md#raw-container-shell)) rendered with `@xterm/xterm` +
`@xterm/addon-fit` -- the only two frontend dependencies here that aren't
either React/Vite/Tailwind plumbing or a Radix primitive. `Dockerfile`
builds it in its own Node stage and copies the built `dist/` into the final
image; there's nothing to install/build locally unless you're running
outside Docker (see [Running locally](#running-locally)).

(An earlier vanilla-JS/no-build version, and an htmx+Alpine.js/server-rendered-HTML
prototype, were both built and deployed for side-by-side comparison before
settling on this one -- removed once the React version was picked, nothing
left to maintain from either.)

## Checks before calling a change done

```sh
export CGO_ENABLED=0
go build ./... && go vet ./... && gofmt -l . && go test ./...
cd web && npm install && npm run build
helm lint charts/agenthive charts/agenthive-instance
```

These only prove the code builds. [`AGENTS.md`](../AGENTS.md) explains how to
verify a change against a real cluster.
