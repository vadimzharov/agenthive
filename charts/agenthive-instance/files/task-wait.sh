#!/bin/sh
# Shared readiness wait for task-mode instances. Sourced by each agent's
# entrypoint in the task-mode branch, before the CLI is invoked. Uses
# POSIX sh only (no bashisms -- the opencode image may not have bash).
#
# Expects AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS (default 300) and
# AGENTHIVE_BUILDKIT_ENABLED (true/false) to be set by the chart.
# BUILDKIT_HOST and REGISTRY_HOST come from the pod env.
#
# Exit codes: 42 = buildkitd timeout, 43 = registry timeout.

wait_for_workload() {
    workload=$1
    probe=$2
    timeout=${AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS:-300}
    case "$timeout" in
        ''|*[!0-9]*) printf 'WARNING: invalid readiness timeout %s, using 300s\n' "$timeout" >&2; timeout=300 ;;
    esac
    elapsed=0
    next_log=0
    while [ "$elapsed" -lt "$timeout" ]; do
        if sh -c "$probe" >/dev/null 2>&1; then
            printf '%s ready after %ss\n' "$workload" "$elapsed"
            return 0
        fi
        if [ "$elapsed" -ge "$next_log" ]; then
            printf 'waiting for %s… (%ss)\n' "$workload" "$elapsed"
            next_log=$((next_log + 12))
        fi
        sleep 1
        elapsed=$((elapsed + 1))
    done
    printf 'timed out waiting for %s after %ss\n' "$workload" "$timeout" >&2
    return 1
}

if [ -n "${BUILDKIT_HOST:-}" ] && [ "${AGENTHIVE_BUILDKIT_ENABLED:-false}" = "true" ]; then
    wait_for_workload buildkitd 'buildctl debug workers' || exit 42
fi
if [ -n "${REGISTRY_HOST:-}" ]; then
    wait_for_workload registry 'curl --fail --silent --show-error "http://${REGISTRY_HOST}/v2/"' || exit 43
fi
