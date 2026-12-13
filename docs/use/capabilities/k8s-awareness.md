# Kubernetes awareness

The Kubernetes awareness capability adds an informational skill that tells
the agent it runs in a Kubernetes pod. It provides context about the
hosting environment so the agent can understand its constraints and
capabilities. It adds no infrastructure, no sidecars, and no Kubernetes
API access.

## How to enable and configure

Add **Kubernetes awareness** on the **Capabilities** step. No configuration
is needed.

## What it tells the agent

The skill explains:

- **Logs**: stdout/stderr are captured by the kubelet, not a local log
  file the agent controls.
- **Restarts**: if the container crashes or its node is replaced,
  Kubernetes restarts it from the same image — anything not written to a
  mounted persistent volume is lost.
- **Networking**: the pod reaches bundled services (buildkitd, the
  registry) by Kubernetes Service DNS name, read from environment
  variables — never by guessing an IP.
- **No cluster access by default**: this is informational only. If the
  Kubernetes sandbox capability is also enabled, it grants admin access to
  one separate namespace.

## Prerequisites

- **Agent type**: all types
- **Mode**: persistent and task
- **Toolbox**: no

## Egress

This capability declares no egress requirements. It adds no network
access, only informational skill text. The agent reaches the
kube-apiserver only if the k8s-sandbox capability is also enabled.

## Fleet settings

The Hive label (default: `K8S`) is configurable on the Harness page under
**Capabilities → K8s Awareness → Fleet settings**.

## See also

- [The harness](../../concepts/harness.md): the agent's runtime environment
- [Kubernetes sandbox](k8s-sandbox.md): actual cluster access
