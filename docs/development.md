# Development

How to run AgentHive from source and where things live. The rules for
changing this repo (build checks, verifying on the dev cluster, image tags,
the issue and PR workflow) are in [`AGENTS.md`](../AGENTS.md); releases are in
[`RELEASING.md`](../RELEASING.md).

## Repo layout

```
cmd/agenthive/        main() -- wires everything together
api/v1alpha1/             Kubernetes API types (AgentInstance CRD, group agenthive.io) -- see docs/design/operator.md
internal/apiserver/       REST API + static file serving
internal/instances/       domain logic: Provisioner, Store, validation
internal/helmutil/        Helm SDK wrapper (install/upgrade/uninstall)
internal/k8sutil/         Kubernetes client construction
web/                      admin UI -- React + Vite + Tailwind + Radix ("shadcn/ui"-style), built to web/dist and served at "/"
charts/agenthive-instance/ the per-tenant chart AgentHive installs
charts/agenthive/     the chart that deploys AgentHive itself
agents/agent-runtime/     minimal runtime image (tini/su-exec/tmux/ttyd/ps/the Claude+Codex CLIs) mounted into every agent pod -- boots the pod and serves its terminal
agents/agent-tools/       optional toolbox image (kubectl/helm/git/compilers/...) layered on top of the runtime, per instance
agents/claude/            legacy, from-scratch Claude Code agent image -- still works if pointed at deliberately, superseded by agent-runtime + agent-tools + the vendor node:22-alpine image
Dockerfile                builds the AgentHive image
```

## Changing the API types

`api/v1alpha1` holds the `AgentInstance` CRD's Go types. The deepcopy code
(`zz_generated.deepcopy.go`) and the CRD manifest
(`charts/agenthive/templates/crds/agenthive.io_agentinstances.yaml`) are
generated from them by [controller-gen](https://book.kubebuilder.io/reference/controller-gen)
and committed. After changing a type or a `+kubebuilder` marker:

```sh
go install sigs.k8s.io/controller-tools/cmd/controller-gen@v0.23.0
PATH=$PATH:$(go env GOPATH)/bin go generate ./api/...
```

`go test ./api/...` fails if the committed CRD no longer matches the Go
fields. The chart installs the CRD as a regular template, not from Helm's
`crds/` directory, because Helm never upgrades CRDs in `crds/`. It's
annotated `helm.sh/resource-policy: keep`, so `helm uninstall` can't delete
every instance record with it.

## Built-in documentation site

Build the version-matched docs site with the pinned dependencies. The strict
check builds the valid site and verifies that missing page and anchor links
fail the build:

```sh
docker run --rm -v "$PWD":/src -w /src python:3.14.10-slim@sha256:f57c4c23b985d95deea5bc5249e2f9c8a512b4cc9d5d3fd31900cbd2f5f0a604 sh -c "pip install --no-cache-dir --require-hashes -r docs/requirements.lock && hack/check-docs.sh"
```

The generated files go to `docs-site/`. Source runs serve them from `DOCS_DIR`
(default `docs-site`); set that variable to use another build. Container images
serve the generated site from `/app/docs`. Open `/docs/` for the product guide
and `/docs/api/` for the REST API reference.

## Running locally

### Internal TLS rotation timing overrides

Rotation timing can be shortened in tests with these environment variables:
`AGENTHIVE_INTERNAL_TLS_CA_VALIDITY`,
`AGENTHIVE_INTERNAL_TLS_CA_RENEW_BEFORE`,
`AGENTHIVE_INTERNAL_TLS_SWITCH_GRACE`, and
`AGENTHIVE_INTERNAL_TLS_SWITCH_RETIRE`. Each value is a positive Go duration;
the renewal threshold must be shorter than CA validity. These are test-only
overrides, are not chart values, and invalid values prevent startup.

Build the UI once (needs Node; or run the equivalent inside a `node:20-alpine`
container if you don't have Node locally, same as `Dockerfile`'s build stage
does):

```sh
cd web && npm install && npm run build && cd ..
```

Then, against whatever cluster your kubeconfig currently points at:

```sh
AGENTHIVE_AUTH_MODE=none go run ./cmd/agenthive
```

When testing agents with AgentHive access, also set
`AGENTHIVE_SELF_IMAGE_REPOSITORY` and `AGENTHIVE_SELF_IMAGE_TAG` to a
published AgentHive image. The server uses that image to install the `ah`
CLI in created agents; without these settings, they still get the key file
but no `ah` command.

This binds `:8080`, reads `web/dist` from the repo for the UI (`WEB_DIR` env
var if you want to point elsewhere), and uses an `AGENTHIVE_NAMESPACE` of
`agenthive` for its own store (create that namespace first, or
point it at one you already have access to:
`AGENTHIVE_NAMESPACE=default go run ./cmd/agenthive`).

> [!WARNING]
> **Running it from inside a pod** (an agent instance, a dev container):
> AgentHive prefers in-cluster config whenever `KUBERNETES_SERVICE_HOST` is
> set, and then ignores `KUBECONFIG`. It silently talks to the cluster the
> pod runs in, as the pod's ServiceAccount. Unset those variables to make it
> use your kubeconfig:
>
> ```sh
> env -u KUBERNETES_SERVICE_HOST -u KUBERNETES_SERVICE_PORT \
>   KUBECONFIG=<path> AGENTHIVE_NAMESPACE=<store-namespace> AGENTHIVE_AUTH_MODE=none go run ./cmd/agenthive
> ```
>
> A separate `AGENTHIVE_NAMESPACE` also gives you a store of your own, so the
> UI only lists the instances you create from it (handy for screenshots).
> `AGENTHIVE_DEFAULT_TOOLS_IMAGE_*` and `AGENTHIVE_DEFAULT_RUNTIME_IMAGE_*`
> set the toolbox and agent-runtime defaults that the chart's
> `instanceDefaults` would normally provide. Without a runtime image,
> creating an instance fails.
>
> The AgentInstance controller is leader-elected through a Lease in the
> store namespace (`agenthive-controller`). Create, edit and delete wait
> for the controller to apply the change, so a local run that shares its
> store namespace with an AgentHive already running in the cluster only
> completes those requests while it holds the lease: they hang until the
> handler timeout otherwise. A separate `AGENTHIVE_NAMESPACE` avoids that
> too. The CRD must be installed on the cluster (`helm upgrade` of
> `charts/agenthive`, or `kubectl apply -f
> charts/agenthive/templates/crds/`), and your kubeconfig user needs the
> Role from `charts/agenthive/templates/role.yaml` in that namespace.
>
> The leader election uses a 60-second lease duration, 40-second renew
> deadline, and 5-second retry period, so a slow Kubernetes API (etcd on
> a single disk) does not cause the process to exit. The per-request
> timeout for the leader election client is 20 seconds (RenewDeadline/2),
> so a single hanging request cannot consume the entire renew deadline.
> AgentHive also sets client-go's `HTTP2_READ_IDLE_TIMEOUT_SECONDS` (10)
> and `HTTP2_PING_TIMEOUT_SECONDS` (5) unless they are already set, so a
> connection whose packets are dropped is replaced after 15 seconds.
> After an unclean exit the next start waits up to 60 seconds for the old
> lock to expire. Startup steps that need the Kubernetes API retry with a
> growing delay (1 s up to 15 s) on temporary errors; the liveness probe
> on `/healthz` responds with 200 during startup so the pod is not
> restarted while it waits.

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
(see [api/reference/](api/index.md)), plus one WebSocket endpoint (`/api/instances/{name}/shell`, see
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
helm lint charts/agenthive --set auth.mode=none charts/agenthive-instance
```

`AGENTHIVE_AUTH_MODE=none` must be set when running the binary locally.
The `auth.mode` chart value must also be set (to `none`) for `helm lint`
and `helm upgrade` — see [Install AgentHive](admin/install.md) for details.
Local auth (`auth.mode=local`) and proxy auth (`auth.mode=proxy`) are
implemented and documented in the [security reference](reference/security.md).

These only prove the code builds. [`AGENTS.md`](../AGENTS.md) explains how to
verify a change against a real cluster.
