#!/bin/sh
# agent-cli-install (#640): installs an agent CLI from a pinned npm package
# onto the agent's data volume, once per version. Runs as an init container on
# the definition's install.baseImage (node + npm). Every input arrives through
# env vars (never interpolated into this script):
#   CLI_PACKAGE, CLI_VERSION    exact package and version (required)
#   CLI_INTEGRITY               sha512 SRI of the package tarball (optional)
#   CLI_IGNORE_SCRIPTS          "true" adds --ignore-scripts
#   CLI_BIN                     the command to smoke-test with --version
#   AGENT_CLI_DIR               <data>/agent-cli
#   NPM_CONFIG_REGISTRY         optional mirror (fleet setting)
# The package tarball is verified against CLI_INTEGRITY independently of the
# registry; its own dependencies (e.g. the platform binary) are resolved and
# verified by npm against the registry's metadata.
set -eu
: "${CLI_PACKAGE:?}" "${CLI_VERSION:?}" "${AGENT_CLI_DIR:?}"

dir="$AGENT_CLI_DIR/$CLI_PACKAGE@$CLI_VERSION"
if [ -f "$dir/.complete" ]; then
    echo "agent CLI $CLI_PACKAGE@$CLI_VERSION is already installed"
    exit 0
fi

work="$AGENT_CLI_DIR/.work"
# A previous attempt may have died half-way (full volume, network): start clean.
rm -rf "$work" "$dir.tmp" "$dir"
mkdir -p "$work" "$(dirname "$dir")"

echo "installing $CLI_PACKAGE@$CLI_VERSION"
tarball=$(cd "$work" && npm pack --json --pack-destination "$work" "$CLI_PACKAGE@$CLI_VERSION" |
    node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>process.stdout.write(JSON.parse(s)[0].filename))')

if [ -n "${CLI_INTEGRITY:-}" ]; then
    actual=$(node -e 'const c=require("crypto"),f=require("fs");process.stdout.write("sha512-"+c.createHash("sha512").update(f.readFileSync(process.argv[1])).digest("base64"))' "$work/$tarball")
    if [ "$actual" != "$CLI_INTEGRITY" ]; then
        echo "integrity mismatch for $CLI_PACKAGE@$CLI_VERSION: the definition pins $CLI_INTEGRITY, the registry served $actual" >&2
        exit 1
    fi
fi

set -- install -g --prefix "$dir.tmp" --omit=dev --no-audit --no-fund
if [ "${CLI_IGNORE_SCRIPTS:-false}" = "true" ]; then
    set -- "$@" --ignore-scripts
fi
npm "$@" "$work/$tarball"
mv "$dir.tmp" "$dir"

if [ -n "${CLI_BIN:-}" ]; then
    "$dir/bin/$CLI_BIN" --version
fi
touch "$dir/.complete"
rm -rf "$work"

# Keep only this version of the package.
for old in "$AGENT_CLI_DIR/$CLI_PACKAGE"@*; do
    [ "$old" = "$dir" ] && continue
    rm -rf "$old"
done
