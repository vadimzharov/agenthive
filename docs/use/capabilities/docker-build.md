# Docker build (BuildKit)

The Docker build capability runs buildkitd in a separate namespace
(`hive-<id>-build`), giving the agent a BuildKit daemon for building and
pushing container images. The agent uses `buildctl` (from the toolbox) to
send builds to it.

The build namespace uses the `privileged` Pod Security level, whatever the
isolation mode. BuildKit's own isolation — rootless, Kata, or privileged —
is a [fleet setting](../../admin/harness-page.md#buildkit-isolation). The build namespace has its own resource quota and
network policies.

## How to enable and configure

Add **Docker build (BuildKit)** on the **Capabilities** step. Open
**Configure** to set registry credentials for pushes (persistent agents
only): pick a registry credential from your library, or add one on the
[Credentials page](../credentials.md).

## How it works

- The agent reaches buildkitd through the `$BUILDKIT_HOST` environment
  variable.
- Build output is pushed using `buildctl build` with the `type=image`
  exporter.
- The build namespace has a persistent cache PVC (`buildkitd-cache`) that
  survives restarts.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: yes (`buildctl`)

## Security

The build namespace runs at the `privileged` Pod Security level because
buildkitd requires syscalls that baseline Pod Security would block.
BuildKit's own isolation limits the blast radius:

- **Rootless** (default, recommended): UID 1000, non-privileged, no
  `hostPID`. With pod user namespaces (default, needs Kubernetes 1.33+),
  UID 0 inside a build container is not root on the node.
- **Kata**: runs buildkitd in a lightweight VM. Needs a RuntimeClass on
  the cluster.
- **Privileged** (escape hatch): a privileged container on the node.
  Anyone controlling an agent's builds can gain root on the node.

Sandbox workloads cannot reach buildkitd. NetworkPolicy enforcement is
CNI-dependent. See [the security model](../../concepts/security-model.md)
and [the security reference](../../reference/security.md#per-component-privilege-table)
for the full threat model.

## Build egress {#build-egress}

When an admin switches **Agent egress** to **Restricted**, the build
namespace gets its own egress policies, separate from the agent's. **Build
egress** (on the dialog's [Network step](../create-agent.md#network-step))
chooses the presets that `RUN` steps and base-image downloads may reach. A
new agent starts with the fleet default, normally **Internet only**; an
empty list blocks everything but DNS. Changes apply live.

**Pulling a base image needs one more rule.** BuildKit's client
(`buildctl`, in the agent) fetches the registry's access token itself,
and buildkitd then downloads the image. So for a `FROM` that pulls from a
registry, the **agent's own presets** must also allow that registry's
token server: for Docker Hub, `auth.docker.io` on TCP 443. Without it the
build stops at "failed to authorize". A registry names its token server in
the `WWW-Authenticate` header of its `401` answer.

## Fleet settings

Admins configure the buildkitd image, resource limits, and isolation mode
on the Harness page under **Capabilities → Docker build → Fleet settings**.
Changing the isolation mode marks every agent with Docker build as
**Update available**.

Two settings apply under Restricted egress:

- **Default build egress presets**: what a new agent's build egress starts
  with (default: **Internet only**).
- **Owners may change build egress**: whether non-admin owners can change
  an agent's build egress (default: off).

## See also

- [The security reference](../../reference/security.md#per-component-privilege-table):
  per-component privilege table
- [The security model](../../concepts/security-model.md): buildkitd security
