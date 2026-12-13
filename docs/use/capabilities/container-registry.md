# Container registry

The Container registry capability runs an in-cluster container registry
(the official `registry:2` image) in a dedicated namespace
(`hive-<id>-registry`). The agent can push images it builds with BuildKit
to this registry, or pull images from it.

The registry is unauthenticated and uses plain HTTP (no TLS). It exists as
a default push target for `buildctl` builds when no other registry is
configured. NetworkPolicy limits access to the agent's pod and its
buildkitd only.

## How to enable and configure

Add **Container registry** on the **Capabilities** step. No per-agent
configuration is needed. The agent reads the registry endpoint from the
`$REGISTRY_HOST` environment variable.

## How to use it

Push images using `buildctl` with the insecure flag:

```sh
buildctl --addr "$BUILDKIT_HOST" build \
  --frontend dockerfile.v0 \
  --local context=<context-dir> \
  --local dockerfile=<dockerfile-dir> \
  --output type=image,name="$REGISTRY_HOST"/<repo>:<tag>,push=true,registry.insecure=true
```

Verify with `crane ls "$REGISTRY_HOST"/<repo> --insecure`.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: yes (`crane`)

## Security

- The registry has no authentication and no TLS. Access is restricted by
  NetworkPolicy to the agent's pod and its buildkitd.
- NetworkPolicy enforcement is CNI-dependent. On a non-enforcing CNI
  (plain Flannel), the policies are silently a no-op.
- The registry namespace uses `restricted` Pod Security Admission.
- Under **Restricted** egress, the agent's internal connection to its
  registry is always allowed: the agent pod and its buildkitd may reach
  the registry on TCP 5000 through a dedicated allow policy.
- This is not a general-purpose registry. It only holds what gets pushed
  to it during the agent's lifetime.

## Fleet settings

Admins can configure the registry image and resource limits on the
Harness page under **Capabilities → Container registry → Fleet settings**.

## See also

- [Docker build (BuildKit)](docker-build.md): building images to push
- [The security reference](../../reference/security.md): registry security
