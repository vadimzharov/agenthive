# agent-tools

Toolbox images that provide CLI tools to agent pods. The image's filesystem
is copied into each agent pod by an init container, so the agent container
itself can be the unmodified upstream vendor image.

## Images

| Image | For | Commands |
|---|---|---|
| **Developer** (`agenthive-agent-tools`) | General development; default | git, ssh, gh, curl, jq, bash, less, diff, patch, find, grep, lsof, python3, skopeo, go, gofmt, golangci-lint, gcc, make, node, npm, tmux, ttyd, vim, kubectl, helm, crane, buildctl, tini, su-exec, xdg-open |
| **Minimal** (`agenthive-agent-tools-minimal`) | Orchestrator agents, light editing | git, ssh, gh, curl, jq, bash, less, diff, patch, find, grep, lsof, xdg-open |
| **Kubernetes** (`agenthive-agent-tools-k8s`) | Kubernetes cluster debugging | git, ssh, gh, curl, jq, bash, less, diff, patch, find, grep, kubectl, helm, kustomize, stern, k9s, kubectx, kubens, yq, crane, dig, nslookup, openssl, nc, vim, lsof, xdg-open |

## Building

The developer image is built from `Dockerfile`:

```sh
buildctl build --opt filename=Dockerfile --opt platform=linux/amd64 \
  --output type=image,name=<registry>/agenthive-agent-tools:<tag>,push=true \
  agents/agent-tools
```

The minimal and k8s images share `Dockerfile.variants`:

```sh
buildctl build --opt filename=Dockerfile.variants --opt target=minimal --opt platform=linux/amd64 \
  --output type=image,name=<registry>/agenthive-agent-tools-minimal:<tag>,push=true \
  agents/agent-tools

buildctl build --opt filename=Dockerfile.variants --opt target=k8s --opt platform=linux/amd64 \
  --output type=image,name=<registry>/agenthive-agent-tools-k8s:<tag>,push=true \
  agents/agent-tools
```

## Layout

- Static binaries: `/opt/agent-tools/bin`
- Alpine packages (alternate root): `/opt/agent-tools-root`
- Symlink rewrite ensures all paths resolve under any mount prefix
- Device nodes (`/dev`) removed to avoid mknod failures under gVisor
- `lib/apk/exec` removed to avoid permission issues with non-root copy
