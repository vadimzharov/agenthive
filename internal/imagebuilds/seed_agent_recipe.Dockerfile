# Agent recipe: builds a container image with an agent CLI installed globally.
# Build args (supplied by AgentHive from the live AgentDefinition):
#   AGENT_BASE_IMAGE     node:22-alpine (or node:24-alpine for pi)
#   AGENT_PACKAGE        npm package name (e.g. @anthropic-ai/claude-code)
#   AGENT_VERSION        exact version to install
#   AGENT_INTEGRITY      sha512 SRI of the package tarball (optional)
#   AGENT_IGNORE_SCRIPTS "true" to pass --ignore-scripts to npm install
#   AGENT_BIN            binary name to verify on PATH after install (e.g. "claude")
#
# This follows the same install steps as the init container
# (charts/agenthive-instance/files/agent-cli-install.sh): npm pack,
# integrity check, npm install -g from the verified tarball.

ARG AGENT_BASE_IMAGE
FROM ${AGENT_BASE_IMAGE}

ARG AGENT_PACKAGE
ARG AGENT_VERSION
ARG AGENT_INTEGRITY
ARG AGENT_IGNORE_SCRIPTS
ARG AGENT_BIN

RUN set -eux; \
    fail() { echo "FAILED: $1" >&2; if [ -f npm.log ]; then head -20 npm.log >&2; fi; exit 1; }; \
    work="/tmp/agent-install"; \
    mkdir -p "$work"; \
    cd "$work"; \
    npm pack --json --pack-destination "$work" "${AGENT_PACKAGE}@${AGENT_VERSION}" >pack.json 2>npm.log || fail "npm pack failed"; \
    tarball=$(node -e 'process.stdout.write(JSON.parse(require("fs").readFileSync(process.argv[1],"utf8"))[0].filename)' pack.json); \
    if [ -n "${AGENT_INTEGRITY:-}" ]; then \
        actual=$(node -e 'const c=require("crypto"),f=require("fs");process.stdout.write("sha512-"+c.createHash("sha512").update(f.readFileSync(process.argv[1])).digest("base64"))' "$tarball"); \
        if [ "$actual" != "$AGENT_INTEGRITY" ]; then \
            echo "integrity mismatch: expected $AGENT_INTEGRITY, got $actual" >&2; exit 1; \
        fi; \
    fi; \
    set -- install -g --omit=dev --no-audit --no-fund; \
    if [ "${AGENT_IGNORE_SCRIPTS:-false}" = "true" ]; then \
        set -- "$@" --ignore-scripts; \
    fi; \
    npm "$@" "$tarball" 2>&1; \
    rm -rf "$work"; \
    if [ -n "${AGENT_BIN:-}" ]; then \
        command -v "${AGENT_BIN}" || fail "binary ${AGENT_BIN} not found on PATH"; \
    fi
