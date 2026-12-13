#!/usr/bin/env sh
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT/api/v1alpha1"

GEN="$(go env GOPATH)/bin/controller-gen"
if [ ! -x "$GEN" ]; then
	printf '%s\n' "controller-gen v0.23.0 is required; install with: go install sigs.k8s.io/controller-tools/cmd/controller-gen@v0.23.0" >&2
	exit 1
fi
VERSION=$("$GEN" --version)
if [ "$VERSION" != "Version: v0.23.0" ]; then
	printf 'controller-gen v0.23.0 required, found %s\n' "$VERSION" >&2
	exit 1
fi

"$GEN" object paths=./...
"$GEN" crd paths=./... output:crd:artifacts:config="$ROOT/charts/agenthive/templates/crds"
