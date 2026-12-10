# Docker build (BuildKit)

The Docker build capability runs buildkitd in a separate namespace
(`hive-<id>-build`), giving the agent a BuildKit daemon for building and
pushing container images. The agent uses `buildctl` (from the toolbox) to
send builds to it.

The build namespace uses the `privileged` Pod Security level, whatever the
isolation mode. BuildKit's own isolation — rootless, Kata, or privileged —
is a fleet setting. The build namespace has its own resource quota and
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

## Fleet settings

Admins configure the buildkitd image, resource limits, and isolation mode
on the Harness page under **Capabilities → Docker build → Fleet settings**.
Changing the isolation mode marks every agent with Docker build as
**Update available**.

## See also

- [The security reference](../../reference/security.md#per-component-privilege-table):
  per-component privilege table
- [The security model](../../concepts/security-model.md): buildkitd security
