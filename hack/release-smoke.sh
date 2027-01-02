#!/usr/bin/env bash
set -euo pipefail

# release-smoke.sh — full release-test matrix for AgentHive rc verification.
# Drives the matrix documented in docs/release-testing.md against a marked
# test cluster, prints a markdown pass/fail table, and cleans up on exit.

KUBECONFIG_PATH=""
CLUSTER_NAME=""
NAMESPACE=agenthive
ROWS=all
PHASE=all
STATE_FILE=""
PREV_TAG=""
SSH_CREDENTIAL=github-deploy-key
LLM_CREDENTIAL=homelab-creds
LLM_KEY_ENV=LLM_API_KEY
TEST_FORCE_DEGRADED=false
TEST_CREATE_PENDING_ERROR=false
TEST_HTTP_ERROR_HOST=${TEST_HTTP_ERROR_HOST:-}
LOCAL_PORT=0
RECOVER_TIMEOUT=600
DELETE_RECORD_TIMEOUT=180
REQUEST_TIMEOUT=1200
SHORT_TIMEOUT=30
PREFIX=""
CURRENT_ROW=""
AH=""
PF_PID_FILE=""
STATE_PATH=""
SETTINGS_BACKUP_FILE=""
SETTINGS_REMOVED_KEYS_FILE=""
NETWORK_POLICY_BACKUP_FILE=""
GUARD_LABEL_TRIES=15
CUSTOM_SKILL_BACKUP_FILE=""
CUSTOM_SKILL_EXISTED=unknown
FAILURES=0
RESULTS=()
CREATE_FAILURE_DETAIL=""
CREATE_FAILURE_FILE=""
TABLE_PRINTED=false

# Canonical row names (taken from run_row dispatch).
# Keep this list in sync with the case statement in run_row().
VALID_ROWS=(
    create-opencode-browser-off create-opencode-browser-on
    create-claude-browser-off create-claude-browser-on
    create-codex-browser-off create-codex-browser-on
    create-pi-browser-off create-pi-browser-on
    create-opencode-headless-on
    create-claude-headless-on
    create-codex-headless-on
    create-buildkit
    create-sandbox
    create-codeserver
    create-terminal
    create-registry
    create-web-share
    create-telegram
    create-opencode-all-caps
    create-claude-all-caps
    create-codex-all-caps
    create-task
    edit-restart
    stop-start
    create-empty-settings
    restricted-no-presets
    restricted-sandbox-guard
    egress-proxy
    upgrade-rerender
    update-all
    auth-none
    auth-local
    delete
)

# Summary rows: appended after all selected rows, never selectable with --rows.
SUMMARY_ROWS=(controller-panics controller-restarts controller-rbac)
CONTROLLER_PANIC_COUNT=0
declare -A CONTROLLER_PANIC_IDS=()
CONTROLLER_RBAC_COUNT=0
CONTROLLER_RBAC_FIRST_LINE=""
CONTROLLER_START_SNAPSHOT=""
CONTROLLER_END_SNAPSHOT=""

usage() {
    printf '%s\n' \
        'Usage: release-smoke.sh --kubeconfig FILE --cluster-name NAME [options]' \
        '  --namespace NS          AgentHive namespace (default: agenthive)' \
        '  --rows LIST             Comma-separated row names or all (default: all). Names are' \
        '                          validated before any cluster call. Summary rows' \
        '                          (controller-panics, controller-restarts, controller-rbac) are always added and' \
        '                          cannot be selected with --rows.' \
        '  --prefix PREFIX         Explicit unique instance-name prefix' \
        '  --phase PHASE           all, pre-upgrade, post-upgrade, or cleanup (default: all)' \
        '  --state FILE            State file from pre-upgrade (required for post-upgrade/cleanup)' \
        '  --prev-tag TAG          Previous release chart tag (default: highest stable v* below running version)' \
        '  --local-port PORT       Port for port-forward (default: random, 0)' \
        '  --ssh-credential NAME   SSH credential name (default: github-deploy-key)' \
        '  --llm-credential NAME   Env credential name (default: homelab-creds)' \
        '  --llm-key-env NAME      Env key name for LLM API key (default: LLM_API_KEY)' \
        '  --recover-timeout SECS  Timeout for post-upgrade recovery (default: 600)' \
        '  --delete-record-timeout SECS  Timeout for delete row record wait (default: 180)' \
        '  --request-timeout SECS  Timeout for waiting API calls (default: 1200)' \
        '  --self-test             Run offline unit tests' \
        '  --test-force-degraded   Test-only: use a malformed OpenCode model limit to exercise failure diagnostics' \
        '  --test-create-pending-error Test-only: use TEST_HTTP_ERROR_HOST and SSH credentials to hit post-record create errors' \
        '  --help                  Show this help'
}

die() {
    printf 'ERROR: %s\n' "$*" >&2
    exit 1
}

kubectl() {
    env -u KUBERNETES_SERVICE_HOST -u KUBERNETES_SERVICE_PORT KUBECONFIG="$KUBECONFIG_PATH" kubectl "$@"
}

helm() {
    env -u KUBERNETES_SERVICE_HOST -u KUBERNETES_SERVICE_PORT KUBECONFIG="$KUBECONFIG_PATH" helm "$@"
}

fail_row() {
    RESULTS+=("| $1 | FAIL | $2 | $3 |")
    FAILURES=$((FAILURES + 1))
}

pass_row() {
    RESULTS+=("| $1 | PASS | $2 | $3 |")
}

skip_row() {
    RESULTS+=("| $1 | SKIP | - | $2 |")
}

render_results() {
    printf '\n| row | result | duration | detail |\n|---|---|---:|---|\n'
    printf '%s\n' "${RESULTS[@]}"
}

# validate_rows checks --rows names against VALID_ROWS and SUMMARY_ROWS.
# Called after argument parsing, before any cluster call.
# Returns 0 on success, 1 on error (prints to stderr).
validate_rows() {
    [[ "$ROWS" == all ]] && return 0

    # Reject empty string (--rows "") and trailing comma
    if [[ -z "$ROWS" || "$ROWS" == *, ]]; then
        printf 'ERROR: --rows must not be empty or end with a comma\n' >&2
        printf 'Valid row names: %s\n' "$(IFS=,; echo "${VALID_ROWS[*]}")" >&2
        return 1
    fi

    local -a selected=()
    local -a bad_names=()
    local -a summary_hits=()

    IFS=, read -r -a selected <<<"$ROWS"

    local i name
    for i in "${!selected[@]}"; do
        name="${selected[$i]}"
        if [[ -z "$name" ]]; then
            bad_names+=("(empty name at position $((i + 1)))")
            continue
        fi
        local is_summary=false
        for sr in "${SUMMARY_ROWS[@]}"; do
            if [[ "$name" == "$sr" ]]; then
                summary_hits+=("$name")
                is_summary=true
                break
            fi
        done
        if $is_summary; then
            continue
        fi
        local found=false
        for vr in "${VALID_ROWS[@]}"; do
            if [[ "$name" == "$vr" ]]; then
                found=true
                break
            fi
        done
        if ! $found; then
            bad_names+=("$name")
        fi
    done

    if ((${#summary_hits[@]} > 0)); then
        printf 'ERROR: summary row(s) not selectable with --rows (always added automatically): %s\n' \
            "$(IFS=,; echo "${summary_hits[*]}")" >&2
    fi
    if ((${#bad_names[@]} > 0)); then
        printf 'ERROR: unknown row name(s): %s\n' \
            "$(IFS=,; echo "${bad_names[*]}")" >&2
    fi
    if ((${#summary_hits[@]} > 0)) || ((${#bad_names[@]} > 0)); then
        printf 'Valid row names: %s\n' "$(IFS=,; echo "${VALID_ROWS[*]}")" >&2
        return 1
    fi
}

# prune_difference prints lines in $1 that are not in $2 (both sorted).
prune_difference() {
    comm -23 <(printf '%s\n' "$1" | sort -u) <(printf '%s\n' "$2" | sort -u)
}

# ---- Cleanup ----

# delete_instance_via_api deletes a single instance through the API and waits
# for it to disappear from GET /api/instances (never uses kubectl delete).
wait_namespaces_gone() {
    local id=$1 timeout=${2:-120} elapsed=0 suffix ns remaining
    while ((elapsed < timeout)); do
        remaining=0
        for suffix in '' '-build' '-sandbox'; do
            ns="hive-${id}${suffix}"
            if kubectl get namespace "$ns" >/dev/null 2>&1; then
                remaining=1
            fi
        done
        ((remaining == 0)) && return 0
        sleep 2
        elapsed=$((elapsed + 2))
    done
    return 1
}

delete_instance_via_api() {
    local id=$1 timeout=${2:-120}
    local http_code
    http_code=$(ah_curl_wait -o /dev/null -w '%{http_code}' \
        -X DELETE "$AH/api/instances/$id?confirm=true&wait=true") || true
    if [[ "$http_code" != 204 && "$http_code" != 404 ]]; then
        printf 'WARN: DELETE %s returned %s\n' "$id" "$http_code" >&2
        return 1
    fi
    if ! wait_namespaces_gone "$id" "$timeout"; then
        printf 'WARN: namespaces for instance %s remain after %ds\n' "$id" "$timeout" >&2
        return 1
    fi
    local rc
    rc=$(ah_curl_short -o /dev/null -w '%{http_code}' "$AH/api/instances/$id") || true
    if [[ "$rc" != 404 ]]; then
        printf 'WARN: instance record %s still exists (HTTP %s)\n' "$id" "$rc" >&2
        return 1
    fi
}

cleanup_ids() {
    [[ -n "$STATE_PATH" && -f "$STATE_PATH" && -n "$AH" ]] || return 0
    local id name instances
    while IFS= read -r id; do
        [[ -n "$id" ]] || continue
        name=$(ah_curl_short "$AH/api/instances/$id" 2>/dev/null | jq -r '.spec.name // empty' || true)
        if [[ -n "$name" && "$name" == "$PREFIX"-* ]]; then
            delete_instance_via_api "$id" 120 || true
        fi
    done < <(jq -r '.ids[]?' "$STATE_PATH" 2>/dev/null || true)
    instances=$(ah_curl_short "$AH/api/instances" 2>/dev/null || true)
    while IFS= read -r id; do
        [[ -n "$id" ]] || continue
        delete_instance_via_api "$id" 120 || true
    done < <(jq -r --arg prefix "$PREFIX-" '[.[] | select(.spec.name | startswith($prefix)) | .spec.id] | .[]' <<<"$instances" 2>/dev/null || true)
    instances=$(ah_curl_short "$AH/api/instances" 2>/dev/null || true)
    local remaining
    remaining=$(jq -r --arg prefix "$PREFIX-" '[.[] | select(.spec.name | startswith($prefix)) | .spec.name] | join(",")' <<<"$instances" 2>/dev/null || true)
    [[ -z "$remaining" ]] || printf 'WARN: run instance records remain after cleanup: %s\n' "$remaining" >&2
}

cleanup_creds() {
    [[ -n "$STATE_PATH" && -f "$STATE_PATH" && -n "$AH" ]] || return 0
    local cred_id http_code
    while IFS= read -r cred_id; do
        [[ -n "$cred_id" ]] || continue
        http_code=$(ah_curl_short -o /dev/null -w '%{http_code}' \
            -X DELETE "$AH/api/credentials/$cred_id") || true
        if [[ "$http_code" != 204 && "$http_code" != 404 ]]; then
            printf 'WARN: DELETE credential %s returned %s\n' "$cred_id" "$http_code" >&2
        fi
    done < <(jq -r '.credIds[]?' "$STATE_PATH" 2>/dev/null || true)
    # Final leftover check: fail loudly if a credential with the run prefix remains.
    local creds remaining
    creds=$(ah_curl_short "$AH/api/credentials" 2>/dev/null || true)
    remaining=$(jq -r --arg prefix "$PREFIX-" '[.[] | select(.name | startswith($prefix)) | .name] | join(",")' <<<"$creds" 2>/dev/null || true)
    if [[ -n "$remaining" ]]; then
        printf 'ERROR: run credentials remain after cleanup: %s\n' "$remaining" >&2
        return 1
    fi
    return 0
}

# cleanup_row_ids deletes the IDs registered for a single row, waits for
# their instance records to disappear, so at most one row's agents exist
# at a time. (Review round 2, point 1.) Failed deletions are kept
# registered in the state file so the final cleanup() or delete row can
# retry them. If any deletion fails and the row currently shows PASS, the
# row is downgraded to FAIL. Returns 0 when all deletions succeeded, 1
# when any failed.
cleanup_row_ids() {
    local row=$1
    local row_ids_file="$STATE_PATH-row-$row.ids"
    [[ -f "$row_ids_file" ]] || return 0
    local id failed_ids=()
    while IFS= read -r id; do
        [[ -n "$id" ]] || continue
        if delete_instance_via_api "$id" 120; then
            unregister_id "$id"
        else
            failed_ids+=("$id")
        fi
    done < "$row_ids_file"
    if ((${#failed_ids[@]} > 0)); then
        # Keep failed IDs registered for final cleanup/retry.
        # Rewrite row file with only the failed IDs so the delete row can
        # retry them later.
        printf '%s\n' "${failed_ids[@]}" >"$row_ids_file"
        printf 'WARN: cleanup_row_ids(%s): %d deletion(s) failed, kept for final cleanup: %s\n' \
            "$row" "${#failed_ids[@]}" "$(IFS=' '; echo "${failed_ids[*]}")" >&2
        record_row_cleanup_failure "$row" "${#failed_ids[@]}"
        return 1
    fi
    rm -f "$row_ids_file"
    return 0
}

cleanup_row_creds() {
    local row=$1
    local row_creds_file="$STATE_PATH-row-$row.creds"
    [[ -f "$row_creds_file" ]] || return 0
    local cred_id http_code
    while IFS= read -r cred_id; do
        [[ -n "$cred_id" ]] || continue
        http_code=$(ah_curl_short -o /dev/null -w '%{http_code}' \
            -X DELETE "$AH/api/credentials/$cred_id") || true
        if [[ "$http_code" == 204 || "$http_code" == 404 ]]; then
            unregister_cred_id "$cred_id"
        else
            printf 'WARN: cleanup_row_creds(%s): DELETE credential %s returned %s, kept for final cleanup\n' \
                "$row" "$cred_id" "$http_code" >&2
        fi
    done < "$row_creds_file"
    rm -f "$row_creds_file"
}

record_row_cleanup_failure() {
    local row=$1 count=$2 i
    for ((i=${#RESULTS[@]}-1; i>=0; i--)); do
        if [[ "${RESULTS[$i]}" == "| $row | "* ]]; then
            if [[ "${RESULTS[$i]}" == *'| PASS |'* ]]; then
                RESULTS[$i]="${RESULTS[$i]/| PASS |/| FAIL |}"
                FAILURES=$((FAILURES + 1))
            elif [[ "${RESULTS[$i]}" != *'| FAIL |'* ]]; then
                RESULTS[$i]="${RESULTS[$i]/| SKIP |/| FAIL |}"
                FAILURES=$((FAILURES + 1))
            fi
            RESULTS[$i]="${RESULTS[$i]% |}; cleanup deletion failed for $count instance(s) (retained for retry) |"
            return 0
        fi
    done
    fail_row "$row" - "cleanup deletion failed for $count instance(s) (retained for retry)"
}

stop_port_forward() {
    local lock_file="${PF_PID_FILE:+${PF_PID_FILE}.lock}"
    if [[ -n "$PF_PID_FILE" && -f "$PF_PID_FILE" ]]; then
        local pid
        pid=$(<"$PF_PID_FILE")
        kill "$pid" 2>/dev/null || true
        rm -f "$PF_PID_FILE"
    fi
    [[ -z "$lock_file" ]] || rm -f "$lock_file"
}

cleanup() {
    local status=$?
    # Print partial results table on error if it hasn't been printed yet.
    # Only the main shell runs cleanup as its EXIT trap; subshells (command
    # substitutions) inherit the function but don't have the trap.
    if ((status != 0)) && ! $TABLE_PRINTED && ((${#RESULTS[@]} > 0)); then
        render_results
    fi
    cleanup_ids
    cleanup_creds || status=1
    if [[ -n "$CUSTOM_SKILL_BACKUP_FILE" && -f "$CUSTOM_SKILL_BACKUP_FILE" && "$CUSTOM_SKILL_EXISTED" != unknown ]]; then
        if [[ "$CUSTOM_SKILL_EXISTED" == true ]]; then
            local skill_code
            skill_code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/custom-skills/smoke-custom" \
                -H 'Content-Type: application/json' --data-binary "@$CUSTOM_SKILL_BACKUP_FILE" 2>/dev/null || true)
            [[ "$skill_code" == 200 ]] || status=1
        else
            local skill_code
            skill_code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X DELETE "$AH/api/custom-skills/smoke-custom" 2>/dev/null || true)
            [[ "$skill_code" == 204 || "$skill_code" == 404 ]] || status=1
        fi
        rm -f "$CUSTOM_SKILL_BACKUP_FILE"
        CUSTOM_SKILL_BACKUP_FILE=""
    fi
    [[ -z "$CREATE_FAILURE_FILE" ]] || rm -f "$CREATE_FAILURE_FILE"
    # Restore settings if a backup exists (from a partially-run empty-settings row).
    if [[ -n "$SETTINGS_BACKUP_FILE" && -f "$SETTINGS_BACKUP_FILE" ]]; then
        if _restore_settings "$SETTINGS_BACKUP_FILE" && _settings_restored "$SETTINGS_BACKUP_FILE" "$SETTINGS_REMOVED_KEYS_FILE"; then
            rm -f "$SETTINGS_BACKUP_FILE" "$SETTINGS_REMOVED_KEYS_FILE"
        else
            _keep_settings_backup "$SETTINGS_BACKUP_FILE" "$SETTINGS_REMOVED_KEYS_FILE"
            status=1
        fi
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
    fi
    if [[ -n "$NETWORK_POLICY_BACKUP_FILE" && -f "$NETWORK_POLICY_BACKUP_FILE" && -n "$AH" ]]; then
        local network_code
        network_code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/settings/network-policy" -H 'Content-Type: application/json' --data-binary "@$NETWORK_POLICY_BACKUP_FILE" 2>/dev/null || true)
        if [[ "$network_code" != 200 ]]; then
            printf 'WARNING: network policy settings were not restored; backup kept (mode 600): %s\n' "$NETWORK_POLICY_BACKUP_FILE" >&2
            status=1
        else
            rm -f "$NETWORK_POLICY_BACKUP_FILE"
        fi
        NETWORK_POLICY_BACKUP_FILE=""
    fi
    stop_port_forward
    return "$status"
}

# _restore_settings puts back the fleet keys that were removed by the
# empty-settings row. It patches *only* the keys that were in the removed-keys
# file, so any other keys AgentHive wrote while the row was running are left
# alone. When the removed-keys file is missing it falls back to the full
# backup (worst-case: overwrites a few extra keys rather than leave settings
# broken).
_restore_settings() {
    local bf="${1:-$SETTINGS_BACKUP_FILE}"
    [[ -f "$bf" ]] || return 0
    local rf="$SETTINGS_REMOVED_KEYS_FILE"
    if [[ -n "$rf" && -f "$rf" ]]; then
        local subset
        subset=$(jq -R -s --slurpfile full "$bf" '
            split("\n") | map(select(length > 0)) |
            reduce .[] as $key ({};
                ($full[0][$key] // null) as $val |
                if $val != null then . + {($key): $val} else . end)
        ' "$rf")
        [[ -n "$subset" && "$subset" != "{}" ]] || return 0
        kubectl -n "$NAMESPACE" patch cm agent-settings --type merge \
            -p "{\"data\":$subset}" >/dev/null 2>&1
    else
        local restore_patch
        restore_patch=$(jq -c '.' "$bf")
        kubectl -n "$NAMESPACE" patch cm agent-settings --type merge \
            -p "{\"data\":$restore_patch}" >/dev/null 2>&1
    fi
}

# _settings_restored checks that every removed key is back with its backed-up
# value. It compares checksums and never prints a value.
_settings_restored() {
    local bf=$1 rf=$2 current want got
    current=$(kubectl -n "$NAMESPACE" get cm agent-settings -o json 2>/dev/null | jq -c '.data // {}') || return 1
    want=$(jq -r --rawfile keys "$rf" '($keys | split("\n") | map(select(length > 0))) as $k | [$k[] as $key | "\($key)=\(.[$key] // "")"] | sort | .[]' "$bf" | sha256sum)
    got=$(jq -r --rawfile keys "$rf" '($keys | split("\n") | map(select(length > 0))) as $k | [$k[] as $key | "\($key)=\(.[$key] // "")"] | sort | .[]' <<<"$current" | sha256sum)
    [[ "$want" == "$got" ]]
}

# _finish_settings_restore restores the removed keys, verifies them, and only
# then deletes the backup; otherwise it keeps the backup and warns.
_finish_settings_restore() {
    local bf=$SETTINGS_BACKUP_FILE rf=$SETTINGS_REMOVED_KEYS_FILE rc=0
    [[ -n "$bf" && -f "$bf" ]] || return 0
    if _restore_settings "$bf" && _settings_restored "$bf" "$rf"; then
        rm -f "$bf" "$rf"
    else
        _keep_settings_backup "$bf" "$rf"
        rc=1
    fi
    SETTINGS_BACKUP_FILE=""
    SETTINGS_REMOVED_KEYS_FILE=""
    return $rc
}

# _keep_settings_backup leaves the backup in place and says where it is, so an
# operator can restore by hand. Values are never printed.
_keep_settings_backup() {
    printf 'WARNING: agent-settings was NOT fully restored. Backup kept (mode 600): %s\n' "$1" >&2
    printf '         Removed keys listed in: %s\n' "$2" >&2
}

# ---- State ----

register_id() {
    local id=$1 tmp
    tmp=$(mktemp)
    jq --arg id "$id" '.ids += [$id]' "$STATE_PATH" >"$tmp"
    mv "$tmp" "$STATE_PATH"
    # Also track per-row for per-row cleanup (review round 2, point 1).
    if [[ -n "$CURRENT_ROW" ]]; then
        printf '%s\n' "$id" >>"$STATE_PATH-row-$CURRENT_ROW.ids"
    fi
}

unregister_id() {
    local id=$1 tmp
    tmp=$(mktemp)
    jq --arg id "$id" '.ids = [(.ids // [])[] | select(. != $id)] | .recoverIds = [(.recoverIds // [])[] | select(. != $id)]' "$STATE_PATH" >"$tmp"
    mv "$tmp" "$STATE_PATH"
}

# Credential tracking — separate from instance IDs so cleanup deletes
# them through the credentials API, not the instances API.

register_cred_id() {
    local id=$1 tmp
    tmp=$(mktemp)
    jq --arg id "$id" '.credIds += [$id]' "$STATE_PATH" >"$tmp"
    mv "$tmp" "$STATE_PATH"
    if [[ -n "$CURRENT_ROW" ]]; then
        printf '%s\n' "$id" >>"$STATE_PATH-row-$CURRENT_ROW.creds"
    fi
}

unregister_cred_id() {
    local id=$1 tmp
    tmp=$(mktemp)
    jq --arg id "$id" '.credIds = [(.credIds // [])[] | select(. != $id)]' "$STATE_PATH" >"$tmp"
    mv "$tmp" "$STATE_PATH"
}

# ---- Helpers ----

# ah_curl_short — curl with a short timeout for non-blocking GETs/DELETEs.
ah_curl_short() {
    ah_curl_retry "$SHORT_TIMEOUT" short "$@"
}

# ah_curl_wait — curl with --max-time for calls that block (wait=true).
ah_curl_wait() {
    ah_curl_retry "$REQUEST_TIMEOUT" wait "$@"
}

# ah_curl_retry leaves curl's output and write-out handling untouched. Curl's
# exit code distinguishes a missing response from an HTTP error (including 22
# when the caller uses --fail). Each attempt's stdout goes to a file and only
# the last attempt's is passed on: curl prints -w output (000) for a failed
# connection too, and a caller must not see "000200".
ah_curl_retry() {
    local out rc=0
    out=$(mktemp "${TMPDIR:-/tmp}/ah-curl.XXXXXX")
    ah_curl_attempts "$out" "$@" || rc=$?
    cat "$out"
    rm -f "$out"
    return "$rc"
}

ah_curl_attempts() {
    local out=$1 timeout=$2 kind=$3 method=GET arg rc started=$SECONDS health
    shift
    shift 2
    local -a args=("$@")
    for ((i = 0; i < ${#args[@]}; i++)); do
        if [[ "${args[$i]}" == -X || "${args[$i]}" == --request ]]; then
            method=${args[$((i + 1))]:-GET}
            break
        fi
    done
    local retryable=false
    [[ "$method" == GET ]] && retryable=true
    while :; do
        curl -sS --max-time "$timeout" "${args[@]}" >"$out" && return 0
        rc=$?
        [[ "$rc" == 22 ]] && return "$rc"
        if [[ "$retryable" != true ]]; then
            local write_url="" state_code=""
            for arg in "${args[@]}"; do [[ "$arg" == http://* || "$arg" == https://* ]] && write_url=$arg; done
            if [[ -n "$write_url" ]]; then
                start_port_forward ensure || true
                state_code=$(ah_curl_short -o /dev/null -w '%{http_code}' "${write_url%%\?*}" 2>/dev/null) || state_code=000
                if [[ "$method" == DELETE && "$state_code" != 000 ]]; then
                    curl -sS --max-time "$timeout" "${args[@]}" >"$out"
                    return $?
                fi
                printf 'ERROR: %s %s had no HTTP response; reconnected and checked state (HTTP %s), not retried\n' \
                    "$method" "${write_url%%\?*}" "$state_code" >&2
            fi
            return "$rc"
        fi
        if [[ "$kind" == wait && "$rc" == 28 ]]; then
            health=$(curl -sS --max-time 3 "$AH/healthz" 2>/dev/null) || health=""
            if [[ -n "$health" ]]; then return "$rc"; fi
        fi
        if ((SECONDS - started >= 60)); then
            return "$rc"
        fi
        if ! start_port_forward ensure; then
            sleep 2
            continue
        fi
        sleep 2
    done
}

# buildkit_transient INSTANCE_JSON — true while the agent only waits for a
# buildkitd rollout: Updating with "starting: buildkitd 0/1 ready" while the
# new pod starts, or Degraded with "buildkitd: ... not ready yet" while the old
# pod still counts.
buildkit_transient() {
    local phase message
    phase=$(jq -r '.phase' <<<"$1")
    message=$(jq -r '.message // empty' <<<"$1")
    [[ ( "$phase" == Updating && "$message" == "starting: buildkitd "* ) ||
       ( "$phase" == Degraded && "$message" == *"buildkitd: "*"not ready yet"* ) ]]
}

# wait_buildkit_ready ID INSTANCE_JSON — print the agent's JSON once it has
# left the transient state BuildKit goes through after a re-render: Update
# rolls out a changed buildkitd pod template (Helm is already deployed), see
# buildkit_transient. Re-fetches every 5 s for up to 120 s, then prints
# whatever it has, so the caller still asserts the final phase. Returns 1 if a
# GET fails.
wait_buildkit_ready() {
    local id=$1 instance=$2 waited=0
    while buildkit_transient "$instance" && [[ $waited -lt 120 ]]; do
        sleep 5
        waited=$((waited + 5))
        instance=$(ah_curl_short "$AH/api/instances/$id") || return 1
    done
    printf '%s' "$instance"
}

# classify_state_ids writes ids and recoverIds into the state file.
# Args: <state-file> <healthy-fn>
#   healthy-fn <id> returns 0 when the agent came up on the previous release
#   (pre-upgrade: its manifest was saved and its phase is Running/Succeeded).
# Healthy IDs go into .ids (Updated after the upgrade); the others go into
# .recoverIds (kept to see whether the new release recovers them). A failed
# create can still leave a Helm release (e.g. pending-install on v0.5.4), so
# "has a release" alone isn't enough.  .ids is replaced in-place.
classify_state_ids() {
    local state_file=$1 has_release_fn=$2
    local all_ids=() release_ids=() recover_ids=()
    while IFS= read -r id; do
        [[ -n "$id" ]] || continue
        all_ids+=("$id")
    done < <(jq -r '.ids[]?' "$state_file" 2>/dev/null || true)
    for id in "${all_ids[@]}"; do
        if "$has_release_fn" "$id"; then
            release_ids+=("$id")
        else
            recover_ids+=("$id")
        fi
    done
    local tmp ids_json recover_json
    tmp=$(mktemp)
    if ((${#release_ids[@]} > 0)); then
        ids_json=$(printf '%s\n' "${release_ids[@]}" | jq -R . | jq -s .)
    else
        ids_json="[]"
    fi
    if ((${#recover_ids[@]} > 0)); then
        recover_json=$(printf '%s\n' "${recover_ids[@]}" | jq -R . | jq -s .)
    else
        recover_json="[]"
    fi
    jq --argjson ids "$ids_json" --argjson recoverIds "$recover_json" \
        '.ids = $ids | .recoverIds = $recoverIds' "$state_file" >"$tmp"
    mv "$tmp" "$state_file"
}

# wait_records_gone polls a lister function until it prints nothing.
# Args: <lister-fn> <timeout> <interval>
#   lister-fn prints remaining names (one per line), or nothing when empty.
# Returns 0 when the lister prints nothing, 1 on timeout.
# On timeout prints the leftover names to stderr.
wait_records_gone() {
    local lister_fn=$1 timeout=$2 interval=${3:-2}
    local elapsed=0 leftover
    while ((elapsed < timeout)); do
        leftover=$("$lister_fn")
        if [[ -z "$leftover" ]]; then
            return 0
        fi
        sleep "$interval"
        elapsed=$((elapsed + interval))
    done
    printf 'wait_records_gone timeout after %ds: %s\n' "$elapsed" "$leftover" >&2
    return 1
}

credential_id() {
    local name=$1 kind=$2
    ah_curl_short "$AH/api/credentials" | jq -r --arg name "$name" --arg kind "$kind" \
        '[.[] | select(.name == $name and .kind == $kind) | .id][0] // empty'
}

# init_port_forward reserves the local endpoint and creates the persistent PID
# file once. Restarts reuse both, including when called in a command subshell.
init_port_forward() {
    PF_PID_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-pf.XXXXXX")
    rm -f "$PF_PID_FILE"
    local port=$LOCAL_PORT
    if [[ "$port" -eq 0 ]]; then
        port=$(python3 -c 'import socket;s=socket.socket();s.bind(("",0));print(s.getsockname()[1]);s.close()')
    fi
    AH="http://127.0.0.1:${port}"
}

# start_port_forward (re)starts a detached forward on the same local port.
# flock serializes reconnect attempts from helpers running in subshells.
start_port_forward() {
    [[ -n "$PF_PID_FILE" ]] || init_port_forward
    local port=${AH##*:} lock_file="${PF_PID_FILE}.lock" old_pid
    exec 9>"$lock_file"
    flock 9
    if [[ "${1:-restart}" == ensure ]] && curl -fsS --max-time 3 "$AH/healthz" >/dev/null 2>&1; then
        flock -u 9
        exec 9>&-
        return 0
    fi
    if [[ -f "$PF_PID_FILE" ]]; then
        old_pid=$(<"$PF_PID_FILE")
        if [[ -n "$old_pid" ]] && kill -0 "$old_pid" 2>/dev/null; then
            kill "$old_pid" 2>/dev/null || true
            wait "$old_pid" 2>/dev/null || true
        fi
        rm -f "$PF_PID_FILE"
    fi
    setsid env -u KUBERNETES_SERVICE_HOST -u KUBERNETES_SERVICE_PORT KUBECONFIG="$KUBECONFIG_PATH" \
        kubectl -n "$NAMESPACE" port-forward svc/agenthive "${port}:80" \
        9>&- >"${TMPDIR:-/tmp}/release-smoke-pf.log" 2>&1 </dev/null &
    printf '%s\n' "$!" >"$PF_PID_FILE"
    sleep 3
    if ! kill -0 "$(<"$PF_PID_FILE")" 2>/dev/null; then
        flock -u 9
        exec 9>&-
        return 1
    fi
    flock -u 9
    exec 9>&-
}

check_guards() {
    [[ -n "$KUBECONFIG_PATH" ]] || die '--kubeconfig is required'
    [[ -n "$CLUSTER_NAME" ]] || die '--cluster-name is required'
    [[ -f "$KUBECONFIG_PATH" ]] || die "kubeconfig file not found: $KUBECONFIG_PATH"
    local marker
    marker=$(kubectl get configmap agenthive-test-cluster -n kube-public -o jsonpath='{.data.name}' 2>/dev/null || true)
    [[ "$marker" == "$CLUSTER_NAME" ]] || die "cluster marker does not match --cluster-name '$CLUSTER_NAME' (found '${marker:-missing}'); refusing to run"
}

valid_run_prefix() { [[ "$1" =~ ^[a-z0-9][a-z0-9-]*[a-z0-9]$ ]]; }

make_state() {
    if [[ "$PHASE" == post-upgrade || "$PHASE" == cleanup ]]; then
        [[ -n "$STATE_FILE" && -f "$STATE_FILE" ]] || die '--state must name the existing pre-upgrade state file'
        STATE_PATH=$STATE_FILE
        PREFIX=$(jq -r '.prefix // empty' "$STATE_PATH")
        [[ -n "$PREFIX" ]] || die 'state file has no run prefix'
    else
        PREFIX=${PREFIX:-"rt-$(date +%s)-$(printf '%04d' "$((RANDOM % 10000))")"}
        if [[ -n "$STATE_FILE" && -s "$STATE_FILE" ]]; then
            die "new run state file must be empty: $STATE_FILE"
        fi
        STATE_PATH=${STATE_FILE:-$(mktemp "${TMPDIR:-/tmp}/release-smoke-state.XXXXXX")}
        valid_run_prefix "$PREFIX" || die 'prefix must be a DNS-safe name prefix'
        (umask 077; printf '{"prefix":"%s","ids":[],"credIds":[]}\n' "$PREFIX" >"$STATE_PATH")
    fi
}

check_prefix_unused() {
    [[ "$PHASE" == post-upgrade || "$PHASE" == cleanup ]] && return 0
    local existing
    existing=$(ah_curl_short "$AH/api/instances" 2>/dev/null) || die 'could not list instances to check run prefix'
    if jq -e --arg prefix "$PREFIX-" '[.[] | select(.spec.name | startswith($prefix))] | length > 0' <<<"$existing" >/dev/null; then
        die "prefix is already in use: $PREFIX"
    fi
}

# ---- Instance creation ----

# find_instance_by_name reads the instance collection until the exact requested
# name appears or 60 seconds pass. It is used only after an ambiguous create.
find_instance_by_name() {
    local wanted=$1 instances found limit=${CREATE_LOOKUP_TIMEOUT:-60} started=$SECONDS
    while ((SECONDS - started <= limit)); do
        instances=$(ah_curl_short "$AH/api/instances" 2>/dev/null) || instances=""
        found=$(jq -c --arg name "$wanted" '[.[] | select((.spec.name // .name // "") == $name)][0] // empty' <<<"$instances" 2>/dev/null || true)
        if [[ -n "$found" && "$found" != null ]]; then
            printf '%s' "$found"
            return 0
        fi
        ((SECONDS - started >= limit)) && break
        sleep 2
    done
    return 1
}

# create_instance sends a POST with ?wait=true, registers the ID (even on
# failure so the trap can clean it up), verifies the spec subset, then
# polls to Running/Succeeded. Returns 0 on success, 1 on any failure.
# The response JSON is printed to stdout on success.
create_instance() {
    local payload=$1 timeout=${2:-300}
    local http_code response id phase elapsed=0 response_file requested_name found
    if [[ "$TEST_FORCE_DEGRADED" == true ]]; then
        payload=$(jq -c '. + {opencodeConfigJson:"{\"model\":\"llm/diagnostic-model\",\"provider\":{\"llm\":{\"npm\":\"@ai-sdk/openai-compatible\",\"name\":\"diagnostic\",\"options\":{\"baseURL\":\"http://127.0.0.1:1\",\"apiKey\":\"unused\"},\"models\":{\"diagnostic-model\":{\"name\":\"diagnostic\",\"limit\":{\"context\":180000}}}}}}"} | del(.repos,.sshCredentialId)' <<<"$payload")
    fi
    if [[ "$TEST_CREATE_PENDING_ERROR" == true ]]; then
        [[ -n "$TEST_HTTP_ERROR_HOST" ]] || die '--test-create-pending-error requires TEST_HTTP_ERROR_HOST'
        local test_ssh_id
        test_ssh_id=$(credential_id "$SSH_CREDENTIAL" ssh) || test_ssh_id=""
        [[ -n "$test_ssh_id" ]] || die "--test-create-pending-error requires SSH credential '$SSH_CREDENTIAL'"
        payload=$(jq -c --arg ssh "$test_ssh_id" --arg host "$TEST_HTTP_ERROR_HOST" '. + {repos:[{url:("ssh://git@" + $host + "/x.git")}],sshCredentialId:$ssh}' <<<"$payload")
    fi
    CREATE_FAILURE_DETAIL=""
    [[ -z "$CREATE_FAILURE_FILE" ]] || : >"$CREATE_FAILURE_FILE"
    response_file=$(mktemp "${TMPDIR:-/tmp}/ah-response.XXXXXX")
    chmod 600 "$response_file"
    requested_name=$(jq -r '.name // empty' <<<"$payload")

    # Use curl without -f so we can read the body on 4xx (review point 1).
    # --max-time from ah_curl_wait turns a stuck create into a timeout.
    http_code=$(ah_curl_wait -o "$response_file" -w '%{http_code}' \
        -X POST "$AH/api/instances?wait=true" \
        -H 'Content-Type: application/json' -d "$payload") || true
    response=$(cat "$response_file" 2>/dev/null || true)

    # A create can have been accepted even when its response was lost. Resolve
    # that ambiguity by exact name before the one permitted second POST.
    if [[ -z "$http_code" || "$http_code" == 000 ]]; then
        if [[ -n "$requested_name" ]] && found=$(find_instance_by_name "$requested_name"); then
            response=$found
            http_code=201
        else
            : >"$response_file"
            http_code=$(ah_curl_wait -o "$response_file" -w '%{http_code}' \
                -X POST "$AH/api/instances?wait=true" \
                -H 'Content-Type: application/json' -d "$payload") || true
            response=$(cat "$response_file" 2>/dev/null || true)
        fi
    fi
    rm -f "$response_file"

    # Register the ID immediately, even on failure/timeout, so the trap can clean up.
    id=$(jq -r '.spec.id // .instance.spec.id // empty' <<<"$response")
    if [[ -n "$id" ]]; then
        register_id "$id"
    fi

    if [[ "$http_code" != 201 ]]; then
        # Keep the actionable API error while excluding spec fields and
        # credential-bearing request data. The controller message is bounded.
        local safe_body
        safe_body=$(jq -c '{error:(.error // ""),instanceExists:(.instanceExists // false),retrying:(.retrying // false),instance:(if .instance then {spec:{id:.instance.spec.id,name:.instance.spec.name},phase:.instance.phase,message:.instance.message} else null end)}' <<<"$response" 2>/dev/null || printf '%s' '{}')
        safe_body=$(format_diagnostic_summary "$safe_body")
        printf 'create HTTP error body: %s\n' "$safe_body" >&2
        CREATE_FAILURE_DETAIL="create HTTP status=$([[ -n "$http_code" ]] && printf '%s' "$http_code" || printf 'unknown')"
        if [[ -n "$id" ]]; then
            local diagnostic_summary
            diagnostic_summary=$(capture_failure_diagnostics "$id") || diagnostic_summary='diagnostics unavailable'
            CREATE_FAILURE_DETAIL+="; $diagnostic_summary"
        fi
        write_create_failure_detail
        return 1
    fi

    if [[ -z "$id" ]]; then
        CREATE_FAILURE_DETAIL='create response missing instance ID'
        write_create_failure_detail
        return 1
    fi

    # Spec subset check (review point 3): compare scalars with ==, objects/arrays with contains.
    if ! check_spec_subset "$payload" "$response"; then
        CREATE_FAILURE_DETAIL='create response did not match requested spec'
        write_create_failure_detail
        return 1
    fi

    # Poll to Running / Succeeded.
    while ((elapsed < timeout)); do
        response=$(ah_curl_short "$AH/api/instances/$id") || { CREATE_FAILURE_DETAIL='instance read failed while waiting'; write_create_failure_detail; return 1; }
        phase=$(jq -r '.phase // empty' <<<"$response")
        if [[ "$phase" == Running || "$phase" == Succeeded ]]; then
            printf '%s\n' "$response"
            return 0
        fi
        if [[ "$phase" == Degraded || "$phase" == Failed ]]; then
            CREATE_FAILURE_DETAIL="instance phase=$phase"
            local diagnostic_summary
            diagnostic_summary=$(capture_failure_diagnostics "$id") || diagnostic_summary='diagnostics unavailable'
            CREATE_FAILURE_DETAIL+="; $diagnostic_summary"
            write_create_failure_detail
            printf '%s\n' "$response"
            return 1
        fi
        sleep 5
        elapsed=$((elapsed + 5))
    done
    CREATE_FAILURE_DETAIL="instance wait timed out after ${timeout}s"
    write_create_failure_detail
    return 1
}

# Persist only sanitized diagnostic labels/statuses. This file handoff survives
# callers that run create_instance in command substitution subshells.
write_create_failure_detail() {
    [[ -n "$CREATE_FAILURE_FILE" ]] || return 0
    printf '%s\n' "$CREATE_FAILURE_DETAIL" >"$CREATE_FAILURE_FILE"
}

create_failure_detail() {
    local fallback=$1 detail=""
    if [[ -n "$CREATE_FAILURE_FILE" && -s "$CREATE_FAILURE_FILE" ]]; then
        detail=$(<"$CREATE_FAILURE_FILE")
    fi
    printf '%s' "${detail:-$fallback}"
}

# Collect bounded, local-only diagnostics for an instance that failed by phase.
# The returned summary is safe for the result table; collection errors never
# change the row result.
capture_failure_diagnostics() {
    local id=$1 instance namespace summary pods events
    instance=$(ah_curl_short "$AH/api/instances/$id" 2>/dev/null) || instance=""
    namespace=$(jq -r '.spec.namespace // empty' <<<"$instance" 2>/dev/null || true)
    if [[ -z "$namespace" ]]; then
        printf '%s\n' "--- failure diagnostics: $CURRENT_ROW ($id) ---" >&2
        printf '%s\n' 'instance record unavailable or has no namespace' >&2
        printf '%s\n' '--- end failure diagnostics ---' >&2
        printf 'diagnostics unavailable'
        return 0
    fi
    printf '%s\n' "--- failure diagnostics: $CURRENT_ROW ($id, $namespace) ---" >&2
    if [[ -z "$instance" ]]; then
        printf '%s\n' 'instance record unavailable' >&2
    else
        printf '%s\n' 'Instance phase/message/conditions:' >&2
        jq '{phase, message, conditions: ([.conditions[]? | {type,status,reason,message}] // [])}' <<<"$instance" >&2 2>/dev/null || printf '%s\n' 'instance diagnostic parse failed' >&2
    fi
    pods=$(kubectl get pods -n "$namespace" -o json 2>&1) || {
        printf 'pod status collection failed: %s\n' "$pods" >&2
        pods=""
    }
    if [[ -n "$pods" ]]; then
        printf '%s\n' 'Pod container statuses (including init containers):' >&2
        jq -r '.items[]? as $p | (($p.status.initContainerStatuses // []) | .[] | ["pod="+$p.metadata.name,"init="+.name,"restarts="+((.restartCount // 0)|tostring),"waiting="+(.state.waiting.reason // ""),"terminated="+(.state.terminated.reason // ""),"exit="+((.state.terminated.exitCode // "")|tostring),"lastMessage="+(.lastTerminationState.terminated.message // "")] | @tsv), (($p.status.containerStatuses // []) | .[] | ["pod="+$p.metadata.name,"container="+.name,"restarts="+((.restartCount // 0)|tostring),"waiting="+(.state.waiting.reason // ""),"terminated="+(.state.terminated.reason // ""),"exit="+((.state.terminated.exitCode // "")|tostring),"lastMessage="+(.lastTerminationState.terminated.message // "")] | @tsv)' <<<"$pods" >&2 || true
    fi
    events=$(kubectl get events -n "$namespace" --field-selector type=Warning -o json 2>&1) || {
        printf 'warning event collection failed: %s\n' "$events" >&2
        events=""
    }
    if [[ -n "$events" ]]; then
        printf '%s\n' 'Recent Warning events (newest first, up to 20):' >&2
        jq -r '[.items[]?] | sort_by(.eventTime // .lastTimestamp // .metadata.creationTimestamp) | reverse | .[:20][] | [(.eventTime // .lastTimestamp // .metadata.creationTimestamp),.reason,.involvedObject.kind,.involvedObject.name,.message] | @tsv' <<<"$events" >&2 || true
    fi
    if [[ -n "$instance" ]]; then
        printf '%s\n' 'Task output (last 40 lines, task-mode only):' >&2
        jq -r '.spec.taskOutput // "" | split("\n") | .[-40:] | join("\n")' <<<"$instance" >&2 2>/dev/null || true
    fi
    printf '%s\n' '--- end failure diagnostics ---' >&2
    # Table summary: the phase message plus only the conditions that are
    # unhealthy (HostConflict=True, or any other condition not True).
    summary=$(jq -r '[.message // empty, ([.conditions[]? | select((.type == "HostConflict" and .status == "True") or (.type != "HostConflict" and .status != "True")) | "\(.type)=\(.status): \(.message // .reason // "")"] | join("; "))] | map(select(length>0)) | join("; ")' <<<"$instance" 2>/dev/null || true)
    format_diagnostic_summary "${summary:-diagnostics captured}"
}

format_diagnostic_summary() {
    local summary=$1
    summary=${summary//$'\n'/ }
    summary=$(sed -E 's/[0-9]{1,3}(\.[0-9]{1,3}){3}/[ip]/g; s/[[:alnum:]-]+(\.[[:alnum:]-]+)+/[host]/g; s/[|]/ /g; s/[[:space:]]+/ /g' <<<"$summary")
    printf '%.200s' "$summary"
}

# check_spec_subset verifies that every field in the request payload
# (except "name") is present in the response spec with the expected value.
# Scalars compare exactly; object fields and array elements compare recursively
# as subsets so API enrichment does not invalidate the requested values.
check_spec_subset() {
    local payload=$1 response=$2
    jq -e --argjson payload "$payload" '
        def subset($actual; $expected):
            if ($expected | type) == "object" then
                ($actual | type) == "object" and
                all($expected | to_entries[];
                    . as $entry | ($actual | has($entry.key)) and
                    subset($actual[$entry.key]; $entry.value))
            elif ($expected | type) == "array" then
                ($actual | type) == "array" and
                all($expected[]; . as $item | any($actual[]; subset(.; $item)))
            else
                $actual == $expected
            end;
        .spec as $spec |
        $payload | to_entries |
        map(select(.key != "name")) |
        all(.[]; . as $entry |
            # AgentHive stores opencodeConfigJson as the seeded file (#812):
            # the same JSON, re-serialized, plus the LLM provider block when
            # an endpoint is set. Compare it parsed.
            if $entry.key == "opencodeConfigJson" and ($entry.value | type) == "string" then
                (($spec.opencodeConfigJson // "") | try fromjson catch null) as $actual |
                ($entry.value | try fromjson catch null) as $expected |
                $expected != null and subset($actual; $expected)
            else
                subset($spec[$entry.key]; $entry.value)
            end)
    ' <<<"$response" >/dev/null 2>&1
}

# exec_check_file runs a marker-based file check inside a container via
# kubectl exec and returns one of three outcomes:
#   "present"  — the file exists (container printed AH_FILE_PRESENT)
#   "absent"   — the file does not exist (container printed AH_FILE_ABSENT)
#   "error:<msg>" — the exec itself failed (container missing, pod not
#                   running, kubectl error, or the output is neither marker)
# The marker approach avoids conflating exit code 1 (file absent) with exit
# code 1 from kubectl exec failures (e.g. "container X is not valid").
# Args: <namespace> <pod> <container> <path>
exec_check_file() {
    local ns=$1 pod=$2 container=$3 path=$4
    local out
    out=$(kubectl exec -n "$ns" "$pod" -c "$container" -- sh -c \
        'if [ -f "$1" ]; then echo AH_FILE_PRESENT; else echo AH_FILE_ABSENT; fi' \
        sh "$path" 2>&1)
    case "$out" in
        AH_FILE_PRESENT) printf 'present' ;;
        AH_FILE_ABSENT)  printf 'absent' ;;
        *)
            # Sanitise the error message (remove paths, truncate).
            local msg
            msg=$(printf '%s' "$out" | sed -E 's|/[^ ]*|/path|g' | tr '\n' ' ' | cut -c1-120)
            printf 'error:%s' "$msg"
            ;;
    esac
}

check_psa() {
    local id=$1 expected=$2 actual
    actual=$(kubectl get namespace "hive-$id" -o jsonpath='{.metadata.labels.pod-security\.kubernetes\.io/enforce}' 2>/dev/null || true)
    [[ "$actual" == "$expected" ]]
}

# check_clone verifies clone via the API (cloneTargets) and then execs
# git status in the agent container (review point 5: use workloadName-0 pod).
check_clone() {
    local id=$1 instance targets path pod container output
    instance=$(ah_curl_short "$AH/api/instances/$id") || return 1
    targets=$(jq '.cloneTargets | length' <<<"$instance")
    ((targets > 0)) || return 1
    path=$(jq -r '.cloneTargets[0].path // empty' <<<"$instance")
    [[ -n "$path" ]] || return 1
    # Use the agent pod: <workloadName>-0 (review point 5).
    local workload
    workload=$(jq -r '.spec.workloadName // empty' <<<"$instance")
    if [[ -n "$workload" ]]; then
        pod="${workload}-0"
    else
        # Fallback: first pod in the namespace.
        pod=$(kubectl get pods -n "hive-$id" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)
    fi
    [[ -n "$pod" ]] || return 1
    # Determine the agent container (review point 5: prefer the default-container annotation).
    container=$(kubectl get pod -n "hive-$id" "$pod" -o jsonpath='{.metadata.annotations.kubectl\.kubernetes\.io/default-container}' 2>/dev/null || true)
    if [[ -n "$container" ]]; then
        output=$(kubectl exec -n "hive-$id" "$pod" -c "$container" -- git -C "$path" status --short 2>/dev/null) || return 1
    else
        # No annotation: use kubectl exec without -c (uses the default container).
        output=$(kubectl exec -n "hive-$id" "$pod" -- git -C "$path" status --short 2>/dev/null) || return 1
    fi
    [[ -z "$output" ]]
}

# A task pod has completed by the time its task Succeeded, so nothing can be
# exec'd in it: check instead that every skill ConfigMap is mounted into the
# agent container under a skills directory. The loader itself (opencode debug
# skill) is checked on the persistent create-opencode rows, same CLI.
check_task_skill_mounts() {
    local id=$1 pod=$2 cm_json pod_json missing
    cm_json=$(kubectl get cm -n "hive-$id" -o json 2>/dev/null) || { printf 'could not list ConfigMaps'; return 1; }
    pod_json=$(kubectl get pod -n "hive-$id" "$pod" -o json 2>/dev/null) || { printf 'could not read task pod'; return 1; }
    missing=$(jq -r --arg prefix "hive-$id-skill-" --argjson pod "$pod_json" '
        [.items[].metadata.name | select(startswith($prefix))] as $cms |
        ($pod.spec.containers[0]) as $c |
        $cms[] | . as $cm |
        ([$pod.spec.volumes[] | select(.configMap.name == $cm) | .name]) as $vols |
        select(($vols | length) == 0 or
               ([$c.volumeMounts[] | select(.name as $n | $vols | index($n)) | select(.mountPath | test("/skills/"))] | length) == 0) |
        $cm' <<<"$cm_json")
    if [[ -z "$(jq -r --arg prefix "hive-$id-skill-" '.items[].metadata.name | select(startswith($prefix))' <<<"$cm_json")" ]]; then
        printf 'no skill ConfigMaps found'; return 1
    fi
    if [[ -n "$missing" ]]; then
        printf 'skill ConfigMaps not mounted in the task pod: %s' "$(paste -sd, <<<"$missing")"; return 1
    fi
    printf 'task pod mounts every skill ConfigMap (loader checked on create-opencode rows)'
}

# Parse names from ConfigMap-backed skill files and compare them to the
# agent CLI's loaded list. Claude Code has no stable machine-readable loader
# diagnostic, so its explicitly labelled file check is the supported fallback.
check_loaded_skills() {
    local id=$1 agent=$2 workload=$3 pod=${4:-${3}-0} cm_json expected actual output container path name missing extra
    cm_json=$(kubectl get cm -n "hive-$id" -o json 2>/dev/null) || return 1
    expected=$(jq --arg prefix "hive-$id-skill-" '{items:[.items[] | select(.metadata.name | startswith($prefix))]}' <<<"$cm_json" | parse_skill_configmaps)
    [[ -n "$expected" ]] || { printf 'no skill ConfigMaps found'; return 1; }
    container=$(kubectl get pod -n "hive-$id" "$pod" -o jsonpath='{.metadata.annotations.kubectl\.kubernetes\.io/default-container}' 2>/dev/null || true)
    local -a exec_args=(exec -n "hive-$id" "$pod")
    [[ -z "$container" ]] || exec_args+=(-c "$container")
    case "$agent" in
        claude)
            local prefix="hive-$id-skill-" skill_dir skill_name
            while IFS=$'\t' read -r skill_dir skill_name; do
                [[ -n "$skill_name" ]] || continue
                output=$(kubectl "${exec_args[@]}" -- sh -c 'p="$HOME/.claude/skills/$1/SKILL.md"; test -s "$p" && cat "$p"' sh "$skill_dir" 2>/dev/null) || {
                    printf 'claude: missing/empty skill file %s' "$skill_name"; return 1;
                }
                check_claude_skill_content "$skill_name" "$output" || { printf 'claude: frontmatter mismatch for %s' "$skill_name"; return 1; }
            done < <(jq -r --arg prefix "$prefix" '.items[]? | select(.metadata.name | startswith($prefix)) | [(.metadata.name | sub("^" + $prefix; "")), ((.data["SKILL.md"] // "") | split("\n") | map(select(startswith("name:"))) | .[0] // "" | sub("^name:[[:space:]]*"; "") | gsub("[\\\"\\047]"; ""))] | @tsv' <<<"$cm_json")
            printf 'claude: files present (loader not checked)'
            ;;
        codex)
            output=$(kubectl "${exec_args[@]}" -- codex debug prompt-input hi 2>&1) || { printf 'codex debug prompt-input failed'; return 1; }
            actual=$(filter_expected_skills "$expected" "$(parse_codex_skills "$output")")
            ;;
        pi)
            local prefix="hive-$id-skill-" skill_dir skill_name
            while IFS=$'\t' read -r skill_dir skill_name; do
                [[ -n "$skill_name" ]] || continue
                output=$(kubectl "${exec_args[@]}" -- sh -c 'p="$HOME/.pi/agent/skills/$1/SKILL.md"; test -s "$p" && cat "$p"' sh "$skill_dir" 2>/dev/null) || { printf 'pi: missing/empty skill file %s' "$skill_name"; return 1; }
                check_claude_skill_content "$skill_name" "$output" || { printf 'pi: frontmatter mismatch for %s' "$skill_name"; return 1; }
            done < <(jq -r --arg prefix "$prefix" '.items[]? | select(.metadata.name | startswith($prefix)) | [(.metadata.name | sub("^" + $prefix; "")), ((.data["SKILL.md"] // "") | split("\n") | map(select(startswith("name:"))) | .[0] // "" | sub("^name:[[:space:]]*"; "") | gsub("\""; "") | gsub("\u0027"; ""))] | @tsv' <<<"$cm_json")
            printf 'pi: files present (loader not checked)'
            return 0
            ;;
        opencode)
            local version
            version=$(kubectl "${exec_args[@]}" -- opencode --version 2>/dev/null || true)
            case "$version" in
                2.* | v2.* | "opencode 2."* | "opencode v2."*)
                    for _ in 1 2 3 4 5; do
                        output=$(kubectl "${exec_args[@]}" -- sh -c 'auth=$(printf "opencode:%s" "$OPENCODE_SERVER_PASSWORD" | base64 | tr -d "\n"); opencode api --server http://127.0.0.1:4096 --header "Authorization: Basic $auth" skill.list' 2>&1) || { printf 'opencode api skill.list failed: %s' "$(tail -n 3 <<<"$output" | tr '\n' ' ' | cut -c1-300)"; return 1; }
                        actual=$(parse_opencode_skills "$output")
                        [[ -n "$actual" ]] && break
                        sleep 2
                    done
                    ;;
                *)
                    output=$(kubectl "${exec_args[@]}" -- opencode debug skill 2>&1) || { printf 'opencode debug skill failed: %s' "$(tail -n 3 <<<"$output" | tr '\n' ' ' | cut -c1-300)"; return 1; }
                    ;;
            esac
            actual=$(parse_opencode_skills "$output")
            ;;
        *) printf 'unsupported agent %s' "$agent"; return 1 ;;
    esac
    if [[ "$agent" != claude ]]; then
        missing=$(prune_difference "$expected" "$actual")
        extra=$(prune_difference "$actual" "$expected")
        if [[ -n "$missing" || -n "$extra" ]]; then
            printf '%s missing=[%s] unexpected=[%s]' "$agent" "${missing//$'\n'/,}" "${extra//$'\n'/,}"
            return 1
        fi
        printf '%s: loaded %s' "$agent" "${actual//$'\n'/,}"
    fi
}

parse_codex_skills() {
    # prompt-input serializes the rendered developer skill inventory as JSON.
    jq -r '.. | objects | select(.type? == "input_text") | .text? // empty' <<<"$1" |
        awk '/^### Available skills[[:space:]]*$/ { in_skills=1; next } /^### / { if (in_skills) in_skills=0 } in_skills && /^- [^:]+:/ { sub(/^- /, ""); sub(/:.*/, ""); print }' | sort -u
}

filter_expected_skills() {
    comm -12 <(printf '%s\n' "$1" | sort -u) <(printf '%s\n' "$2" | sort -u)
}

parse_skill_configmaps() {
    jq -r '.items[]?.data["SKILL.md"] // empty' |
        awk '/^name:[[:space:]]*/ { sub(/^name:[[:space:]]*/, ""); gsub(/["\047]/, ""); sub(/^[[:space:]]+/, ""); sub(/[[:space:]]+$/, ""); if ($0 != "") print $0 }' | sort -u
}

check_claude_skill_content() {
    local expected=$1 content=$2 found
    [[ -n "$content" ]] || return 1
    found=$(sed -nE 's/^name:[[:space:]]*["\047]?([^"\047]+)["\047]?[[:space:]]*$/\1/p' <<<"$content" | head -1)
    [[ "$found" == "$expected" ]]
}

parse_opencode_skills() {
    local names
    names=$(jq -r '.. | objects | select(.name? != null) | select((.location // .path // "") | contains("/skills/")) | .name' <<<"$1" 2>/dev/null || true)
    sort -u <<<"$names"
}

prepare_smoke_custom_skill() {
    local existing code payload
    CUSTOM_SKILL_BACKUP_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-skill.XXXXXX")
    chmod 600 "$CUSTOM_SKILL_BACKUP_FILE"
    code=$(ah_curl_short -o "$CUSTOM_SKILL_BACKUP_FILE" -w '%{http_code}' "$AH/api/custom-skills/smoke-custom" 2>/dev/null || true)
    if [[ "$code" == 200 ]]; then
        CUSTOM_SKILL_EXISTED=true
        jq '{description,body,showOnHive,hiveLabel}' "$CUSTOM_SKILL_BACKUP_FILE" >"$CUSTOM_SKILL_BACKUP_FILE.tmp"
        mv "$CUSTOM_SKILL_BACKUP_FILE.tmp" "$CUSTOM_SKILL_BACKUP_FILE"
    elif [[ "$code" == 404 ]]; then
        CUSTOM_SKILL_EXISTED=false
        rm -f "$CUSTOM_SKILL_BACKUP_FILE"
        printf '{}' >"$CUSTOM_SKILL_BACKUP_FILE"
    else
        return 1
    fi
    payload=$(jq -n '{name:"smoke-custom",description:"Temporary release smoke skill",body:"---\nname: smoke-custom\ndescription: Temporary release smoke skill\n---\n\nConfirm this mounted smoke skill is available."}')
    if [[ "$CUSTOM_SKILL_EXISTED" == true ]]; then
        code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/custom-skills/smoke-custom" -H 'Content-Type: application/json' \
            --data-binary "$(jq -c '. + {description:"Temporary release smoke skill",body:"---\nname: smoke-custom\ndescription: Temporary release smoke skill\n---\n\nConfirm this mounted smoke skill is available."}' "$CUSTOM_SKILL_BACKUP_FILE")" 2>/dev/null || true)
    else
        code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X POST "$AH/api/custom-skills" -H 'Content-Type: application/json' --data-binary "$payload" 2>/dev/null || true)
    fi
    [[ "$code" == 200 || "$code" == 201 ]]
}

# ---- Rows ----

create_headless_row() {
    local row=$1 agent=$2 start=$SECONDS
    local ssh_id payload instance id psa
    ssh_id=$(credential_id "$SSH_CREDENTIAL" ssh) || { cleanup_row_ids "$row"; return 0; }
    if [[ -z "$ssh_id" ]]; then
        skip_row "$row" "SSH credential '$SSH_CREDENTIAL' not found"
        return 0
    fi
    psa=restricted
    payload=$(jq -n --arg name "$PREFIX-$row" --arg agent "$agent" --arg ssh "$ssh_id" \
        '{name:$name, agentType:$agent, capabilities:{toolbox:{},"browser-headless":{}}, repos:[{url:"git@github.com:vadimzharov/agenthive.git"}], sshCredentialId:$ssh}')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" "$(create_failure_detail 'create, wait, or spec check failed')"
        cleanup_row_ids "$row"
        return 0
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "initial health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    if ! check_psa "$id" "$psa"; then
        fail_row "$row" "$((SECONDS-start))s" "PSA mismatch: expected $psa"
        cleanup_row_ids "$row"
        return 0
    fi
    # Verify no browser service or ingress for headless
    local svc_count
    svc_count=$(kubectl get svc -n "hive-$id" -l 'app.kubernetes.io/component=browser' --no-headers 2>/dev/null | wc -l)
    if [[ "$svc_count" -gt 0 ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'headless should have no browser service'
        cleanup_row_ids "$row"
        return 0
    fi
    if ! check_clone "$id"; then
        fail_row "$row" "$((SECONDS-start))s" 'clone API or container check failed'
        cleanup_row_ids "$row"
        return 0
    fi
    # Verify headless skill ConfigMap has non-empty SKILL.md and cdpshot.mjs
    local cm_data skill_size
    cm_data=$(kubectl get cm -n "hive-$id" "hive-$id-skill-browser-headless" -o json 2>/dev/null) || {
        fail_row "$row" "$((SECONDS-start))s" 'headless skill ConfigMap missing'
        cleanup_row_ids "$row"
        return 0
    }
    skill_size=$(jq -r '.data["SKILL.md"] | length // 0' <<<"$cm_data")
    if [[ "$skill_size" -lt 100 ]]; then
        fail_row "$row" "$((SECONDS-start))s" "headless skill SKILL.md too small (${skill_size} bytes)"
        cleanup_row_ids "$row"
        return 0
    fi
    if ! jq -e '.data["cdpshot.mjs"]' <<<"$cm_data" >/dev/null 2>&1; then
        fail_row "$row" "$((SECONDS-start))s" 'headless skill ConfigMap missing cdpshot.mjs'
        cleanup_row_ids "$row"
        return 0
    fi
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "pre-cleanup health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    pass_row "$row" "$((SECONDS-start))s" "phase=Running, PSA=$psa, no browser service, clone clean, skill OK (pod: $(jq -r '.spec.workloadName // "unknown"' <<<"$instance")-0)"
    cleanup_row_ids "$row"
}

create_repo_row() {
    local row=$1 agent=$2 browser=$3 start=$SECONDS
    local ssh_id payload instance id psa
    ssh_id=$(credential_id "$SSH_CREDENTIAL" ssh) || { cleanup_row_ids "$row"; return 0; }
    if [[ -z "$ssh_id" ]]; then
        skip_row "$row" "SSH credential '$SSH_CREDENTIAL' not found"
        return 0
    fi
    psa=restricted
    # The temporary smoke-custom skill exists only when this run prepared it
    # (--phase all): the two-phase release-lab run creates agents without it.
    local skill=false
    [[ "$CUSTOM_SKILL_EXISTED" == unknown ]] || skill=true
    payload=$(jq -n --arg name "$PREFIX-$row" --arg agent "$agent" --arg ssh "$ssh_id" --argjson browser "$browser" --argjson skill "$skill" \
        '{name:$name, agentType:$agent, repos:[{url:"git@github.com:vadimzharov/agenthive.git"}], sshCredentialId:$ssh} + (if $skill then {customSkills:["smoke-custom"]} else {} end) + (if $browser then {capabilities:{toolbox:{},browser:{web:{external:true}}}} else {} end)')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" "$(create_failure_detail 'create, wait, or spec check failed')"
        cleanup_row_ids "$row"
        return 0
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "initial health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    if ! check_psa "$id" "$psa"; then
        fail_row "$row" "$((SECONDS-start))s" "PSA mismatch: expected $psa"
        cleanup_row_ids "$row"
        return 0
    fi
    if ! check_clone "$id"; then
        fail_row "$row" "$((SECONDS-start))s" 'clone API or container check failed'
        cleanup_row_ids "$row"
        return 0
    fi
    local skill_detail
    if ! skill_detail=$(check_loaded_skills "$id" "$agent" "$(jq -r '.spec.workloadName // empty' <<<"$instance")"); then
        fail_row "$row" "$((SECONDS-start))s" "skill load check failed: $skill_detail"
        cleanup_row_ids "$row"
        return 0
    fi
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "pre-cleanup health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    pass_row "$row" "$((SECONDS-start))s" "phase=Running, PSA=$psa, clone clean, $skill_detail (pod: $(jq -r '.spec.workloadName // "unknown"' <<<"$instance")-0)"
    cleanup_row_ids "$row"
}

run_capability_row() {
    local row=$1 field=$2 agent=${3:-opencode} start=$SECONDS
    local payload instance id
    local capability
    case "$field" in
        buildkit) capability=buildkit ;;
        k8s-sandbox) capability=k8s-sandbox ;;
        code-server) capability=code-server ;;
        registry) capability=registry ;;
        terminal) capability=terminal ;;
        web-share) capability=web-share ;;
        telegram) capability=telegram ;;
        *) fail_row "$row" "$((SECONDS-start))s" "unknown capability selector $field"; return 0 ;;
    esac
    local extra_caps='{}'
    [[ "$field" == "k8s-sandbox" ]] && extra_caps='{"browser":{}}'
    payload=$(jq -n --arg name "$PREFIX-$row" --arg agent "$agent" --arg capability "$capability" --argjson extra "$extra_caps" \
        '{name:$name,agentType:$agent,capabilities:({toolbox:{},($capability):{}} + $extra)}')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" "$(create_failure_detail 'create, wait, or spec check failed')"
        cleanup_row_ids "$row"
        return 0
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "initial health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    case "$field" in
        buildkit)
            if ! kubectl get namespace "hive-$id-build" >/dev/null 2>&1; then
                fail_row "$row" "$((SECONDS-start))s" 'build namespace missing'
                cleanup_row_ids "$row"
                return 0
            fi
            local build_psa
            build_psa=$(kubectl get namespace "hive-$id-build" -o jsonpath='{.metadata.labels.pod-security\.kubernetes\.io/enforce}')
            if [[ "$build_psa" != privileged ]]; then
                fail_row "$row" "$((SECONDS-start))s" "build namespace PSA=$build_psa, want privileged"
                cleanup_row_ids "$row"
                return 0
            fi
            ;;
        k8s-sandbox)
            if ! kubectl get namespace "hive-$id-sandbox" >/dev/null 2>&1; then
                fail_row "$row" "$((SECONDS-start))s" 'sandbox namespace missing'
                cleanup_row_ids "$row"
                return 0
            fi
            # Token isolation: agent container has the token, browser sidecar does not.
            local agent_pod
            agent_pod=$(kubectl get pods -n "hive-$id" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)
            if [[ -z "$agent_pod" ]]; then
                fail_row "$row" "$((SECONDS-start))s" 'no agent pod found'
                cleanup_row_ids "$row"
                return 0
            fi
            local agent_token browser_token
            agent_token=$(exec_check_file "hive-$id" "$agent_pod" agent /var/run/secrets/kubernetes.io/serviceaccount/token)
            case "$agent_token" in
                present) ;; # expected
                absent)
                    fail_row "$row" "$((SECONDS-start))s" 'agent container missing SA token'
                    cleanup_row_ids "$row"
                    return 0
                    ;;
                error:*)
                    fail_row "$row" "$((SECONDS-start))s" "exec error in agent container: ${agent_token#error:}"
                    cleanup_row_ids "$row"
                    return 0
                    ;;
            esac
            browser_token=$(exec_check_file "hive-$id" "$agent_pod" browser /var/run/secrets/kubernetes.io/serviceaccount/token)
            case "$browser_token" in
                absent) ;; # expected
                present)
                    fail_row "$row" "$((SECONDS-start))s" 'browser sidecar has SA token (should not)'
                    cleanup_row_ids "$row"
                    return 0
                    ;;
                error:*)
                    fail_row "$row" "$((SECONDS-start))s" "exec error in browser container: ${browser_token#error:}"
                    cleanup_row_ids "$row"
                    return 0
                    ;;
            esac
            ;;
        code-server)
            # Check code-server pod exists. kubectl succeeds for an empty list.
            if ! kubectl get pods -n "hive-$id" -l 'app.kubernetes.io/component=code-server' -o name 2>/dev/null | grep -q .; then
                fail_row "$row" "$((SECONDS-start))s" 'code-server pod not found'
                cleanup_row_ids "$row"
                return 0
            fi
            ;;
        terminal)
            if ! jq -e '.spec.capabilities.terminal != null' <<<"$instance" >/dev/null 2>&1; then
                fail_row "$row" "$((SECONDS-start))s" 'terminal capability is absent'
                cleanup_row_ids "$row"
                return 0
            fi
            ;;
        registry)
            # Check registry namespace exists.
            if ! kubectl get namespace "hive-$id-registry" >/dev/null 2>&1; then
                fail_row "$row" "$((SECONDS-start))s" 'registry namespace missing'
                cleanup_row_ids "$row"
                return 0
            fi
            # Check REGISTRY_HOST env var in agent pod.
            local agent_pod
            agent_pod=$(kubectl get pods -n "hive-$id" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)
            if [[ -n "$agent_pod" ]]; then
                local reg_host
                reg_host=$(kubectl exec -n "hive-$id" "$agent_pod" -c agent -- printenv REGISTRY_HOST 2>/dev/null || true)
                if [[ -z "$reg_host" ]]; then
                    fail_row "$row" "$((SECONDS-start))s" 'REGISTRY_HOST not set in agent'
                    cleanup_row_ids "$row"
                    return 0
                fi
            fi
            ;;
        web-share)
            # No special per-capability check beyond phase=Running and health.
            ;;
        telegram)
            # Check the Telegram skill ConfigMap is mounted in the agent pod.
            local telegram_pod
            telegram_pod=$(kubectl get pods -n "hive-$id" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)
            if [[ -n "$telegram_pod" ]]; then
                if ! kubectl exec -n "hive-$id" "$telegram_pod" -c agent -- sh -c \
                    'test -d /home/opencode/.config/opencode/skills/telegram && echo ok' >/dev/null 2>&1; then
                    fail_row "$row" "$((SECONDS-start))s" 'telegram skill directory not mounted in agent'
                    cleanup_row_ids "$row"
                    return 0
                fi
            fi
            ;;
    esac
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "pre-cleanup health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    pass_row "$row" "$((SECONDS-start))s" "$field enabled"
    cleanup_row_ids "$row"
}

# run_all_caps_row creates an agent with every compatible built-in capability
# from the catalog, asserts phase=Running, waits 30 s, then checks stable health.
run_all_caps_row() {
    local row=$1 agent=$2 start=$SECONDS
    local caps_json cap_ids skipped payload instance id detail

    caps_json=$(ah_curl_short "$AH/api/capabilities" 2>/dev/null) || {
        fail_row "$row" "$((SECONDS-start))s" 'could not list capabilities'
        cleanup_row_ids "$row"
        return 0
    }

    # Build the set of capability IDs to include.
    # Filter: compatible with agent type, persistent mode, skip browser (use full
    # browser, not headless — headless keeps its own row), skip agenthive-access
    # when auth.mode is none, skip conflicts.
    local auth_mode
    auth_mode=$(ah_curl_short "$AH/api/auth/config" 2>/dev/null | jq -r '.mode // "local"' 2>/dev/null || echo "local")

    local chat_enabled
    chat_enabled=$(ah_curl_short "$AH/api/chat" 2>/dev/null | jq -r '.enabled // false' 2>/dev/null || echo "false")

    # Collect IDs and reasons for skipped capabilities.
    cap_ids="[]"
    skipped=""
    while IFS= read -r line; do
        local cap_id cap_agent_types cap_modes cap_conflicts
        cap_id=$(printf '%s' "$line" | jq -r '.id // empty')
        [[ -n "$cap_id" ]] || continue
        cap_agent_types=$(printf '%s' "$line" | jq -c '.compatibility.agentTypes // []')
        cap_modes=$(printf '%s' "$line" | jq -c '.compatibility.modes // []')
        cap_conflicts=$(printf '%s' "$line" | jq -c '.conflictsWith // []')

        # Check agent type compatibility
        if ! jq -e --arg agent "$agent" 'index($agent) != null or index("*") != null' <<<"$cap_agent_types" >/dev/null 2>&1; then
            skipped+="; skipped $cap_id (agent type mismatch)"
            continue
        fi

        # Must support persistent mode
        if ! jq -e 'index("persistent") != null' <<<"$cap_modes" >/dev/null 2>&1; then
            skipped+="; skipped $cap_id (not persistent)"
            continue
        fi

        # Skip capabilities that need an env credential (telegram): this row
        # attaches none, so AgentHive rejects the create with 400. The
        # create-telegram row covers telegram with a throwaway credential.
        if jq -e '(.requires.envCredentialKeys // []) | length > 0' <<<"$line" >/dev/null 2>&1; then
            skipped+="; skipped $cap_id (needs an env credential)"
            continue
        fi

        # Skip agenthive-access when auth.mode is none
        if [[ "$cap_id" == "agenthive-access" && "$auth_mode" == "none" ]]; then
            skipped+="; skipped $cap_id (auth.mode=none)"
            continue
        fi

        # Skip chat when the install has no chat service: AgentHive rejects it
        if [[ "$cap_id" == "chat" && "$chat_enabled" != "true" ]]; then
            skipped+="; skipped $cap_id (chat.enabled=false)"
            continue
        fi

        # adminOnly capabilities (buildkit, k8s-sandbox) stay in: the smoke
        # run is always an admin (auth.mode none treats every caller as one).

        # Skip browser-headless (we use full browser for all-caps)
        if [[ "$cap_id" == "browser-headless" ]]; then
            skipped+="; skipped $cap_id (use browser instead)"
            continue
        fi

        # Skip if conflicts with an already-selected capability
        local has_conflict=false
        while IFS= read -r conflict_id; do
            [[ -n "$conflict_id" ]] || continue
            if jq -e --arg cid "$conflict_id" 'index($cid) != null' <<<"$cap_ids" >/dev/null 2>&1; then
                has_conflict=true
                break
            fi
        done < <(jq -r '.[]?' <<<"$cap_conflicts")
        if $has_conflict; then
            skipped+="; skipped $cap_id (conflicts with selected)"
            continue
        fi

        cap_ids=$(jq -c --arg id "$cap_id" '. + [$id]' <<<"$cap_ids")
    done < <(jq -c '.[]?' <<<"$caps_json")

    # Build payload with all selected capabilities
    local caps_obj="{}"
    while IFS= read -r cid; do
        [[ -n "$cid" ]] || continue
        caps_obj=$(jq -c --arg id "$cid" '. + {($id): {}}' <<<"$caps_obj")
    done < <(jq -r '.[]?' <<<"$cap_ids")

    payload=$(jq -n --arg name "$PREFIX-$row" --arg agent "$agent" --argjson caps "$caps_obj" \
        '{name:$name, agentType:$agent, capabilities:$caps}')
    if [[ "${3:-}" == restricted-no-presets ]]; then
        local restricted_ssh_id
        restricted_ssh_id=$(credential_id "$SSH_CREDENTIAL" ssh) || restricted_ssh_id=""
        if [[ -z "$restricted_ssh_id" ]]; then
            fail_row "$row" "$((SECONDS-start))s" "SSH credential '$SSH_CREDENTIAL' not found"
            return 0
        fi
        # The API omits an empty egressPresets field from the stored spec
        # (omitempty); leave it out so the returned spec matches this request.
        payload=$(jq -c --arg ssh "$restricted_ssh_id" '. + {repos:[{url:"git@github.com:vadimzharov/agenthive.git"}],sshCredentialId:$ssh} | if .capabilities.buildkit then .capabilities.buildkit.buildEgressPresets=[] else . end' <<<"$payload")
    fi

    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" "$(create_failure_detail 'create, wait, or spec check failed')"
        cleanup_row_ids "$row"
        return 0
    fi

    id=$(jq -r '.spec.id' <<<"$instance")

    if [[ "${3:-}" == restricted-no-presets ]]; then
        local current_policy restricted_policy policy_code
        current_policy=$(ah_curl_short "$AH/api/settings/network-policy") || current_policy="{}"
        restricted_policy=$(jq -c '{mode:(.mode // "open"),ingressFrom:(.ingressFrom // []),agentEgress:"restricted"}' <<<"$current_policy")
        policy_code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/settings/network-policy" -H 'Content-Type: application/json' --data "$restricted_policy" || true)
        if [[ "$policy_code" != 200 ]]; then
            fail_row "$row" "$((SECONDS-start))s" "could not switch network policy to Restricted after clone (HTTP $policy_code)"
            cleanup_row_ids "$row"
            return 0
        fi
    fi

    # First health check (immediately after Running)
    local health_detail
    if ! health_detail=$(check_pod_stable_health "$id"); then
        fail_row "$row" "$((SECONDS-start))s" "initial health check failed: $health_detail"
        cleanup_row_ids "$row"
        return 0
    fi

    # Settle period for all-caps rows
    sleep 30

    # Final health check after settle
    if ! health_detail=$(check_pod_stable_health "$id"); then
        fail_row "$row" "$((SECONDS-start))s" "post-settle health check failed: $health_detail"
        cleanup_row_ids "$row"
        return 0
    fi

    if [[ "${3:-}" == restricted-no-presets ]]; then
        local restricted_pod workload reg_host restricted_checks
        workload=$(jq -r '.spec.workloadName // empty' <<<"$instance")
        restricted_pod="${workload}-0"
        restricted_checks=""
        if check_clone "$id"; then restricted_checks+="clone=PASS, "; else fail_row "$row" "$((SECONDS-start))s" 'clone=FAIL (repo directory/git status)'; cleanup_row_ids "$row"; return 0; fi
        if kubectl exec -n "hive-$id" "$restricted_pod" -c agent -- sh -c 'code=$(curl -sS -m 5 -o /dev/null -w "%{http_code}" http://127.0.0.1:7681/ 2>/dev/null || true); [[ "$code" == 401 || "$code" == 200 || "$code" == 204 ]]' >/dev/null 2>&1; then restricted_checks+="terminal=PASS, "; else fail_row "$row" "$((SECONDS-start))s" 'terminal=FAIL (ttyd port 7681)'; cleanup_row_ids "$row"; return 0; fi
        if kubectl exec -n "hive-$id" "$restricted_pod" -c agent -- sh -c 'curl -fsS -m 5 http://127.0.0.1:9222/json/version >/dev/null' >/dev/null 2>&1; then restricted_checks+="browser=PASS, "; else fail_row "$row" "$((SECONDS-start))s" 'browser=FAIL (CDP /json/version)'; cleanup_row_ids "$row"; return 0; fi
        if kubectl exec -n "hive-$id" "$restricted_pod" -c agent -- sh -c 't=$(cat /var/run/secrets/kubernetes.io/serviceaccount/token) && curl -fsSk -m 5 -H "Authorization: Bearer $t" https://kubernetes.default.svc/api/v1/namespaces/hive-'"$id"'-sandbox/pods >/dev/null' >/dev/null 2>&1; then restricted_checks+="sandbox-kubectl=PASS, "; else fail_row "$row" "$((SECONDS-start))s" 'sandbox-kubectl=FAIL'; cleanup_row_ids "$row"; return 0; fi
        reg_host=$(kubectl exec -n "hive-$id" "$restricted_pod" -c agent -- printenv REGISTRY_HOST 2>/dev/null || true)
        if [[ -n "$reg_host" ]] && kubectl exec -n "hive-$id" "$restricted_pod" -c agent -- sh -c 'set -eu; d=$(mktemp -d); trap "rm -rf $d" EXIT; printf smoke >"$d/file"; printf "FROM scratch\\nCOPY file /file\\n" >"$d/Dockerfile"; buildctl --addr "$BUILDKIT_HOST" build --frontend dockerfile.v0 --local context="$d" --local dockerfile="$d" --output "type=image,name=$REGISTRY_HOST/restricted-smoke:check,push=true,registry.insecure=true"' >/dev/null 2>&1; then restricted_checks+="registry-push=PASS, scratch-build=PASS, "; else fail_row "$row" "$((SECONDS-start))s" 'registry-push/scratch-build=FAIL'; cleanup_row_ids "$row"; return 0; fi
        if kubectl exec -n "hive-$id" "$restricted_pod" -c agent -- sh -c 'if curl -fsS -m 5 https://example.com >/dev/null 2>&1; then exit 1; else exit 0; fi' >/dev/null 2>&1; then restricted_checks+="external-curl=FAIL-closed"; else fail_row "$row" "$((SECONDS-start))s" 'external-curl=FAIL (example.com unexpectedly reachable)'; cleanup_row_ids "$row"; return 0; fi
        detail="$restricted_checks; "
    else
        detail=""
    fi

    detail+="caps: $(jq -r 'join(",")' <<<"$cap_ids")"
    [[ -n "$skipped" ]] && detail+="$skipped"
    pass_row "$row" "$((SECONDS-start))s" "phase=Running, health OK, $detail"
    cleanup_row_ids "$row"
}

run_restricted_no_presets_row() {
    local start=$SECONDS row=restricted-no-presets response code
    NETWORK_POLICY_BACKUP_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-network.XXXXXX")
    chmod 600 "$NETWORK_POLICY_BACKUP_FILE"
    if ! response=$(ah_curl_short "$AH/api/settings/network-policy"); then
        fail_row "$row" "$((SECONDS-start))s" 'could not read network policy settings'
        rm -f "$NETWORK_POLICY_BACKUP_FILE"; NETWORK_POLICY_BACKUP_FILE=""; return 0
    fi
    jq '{mode,ingressFrom:(.ingressFrom // []),agentEgress:"open"}' <<<"$response" >"$NETWORK_POLICY_BACKUP_FILE"
    code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/settings/network-policy" -H 'Content-Type: application/json' --data-binary "@$NETWORK_POLICY_BACKUP_FILE" || true)
    if [[ "$code" != 200 ]]; then
        fail_row "$row" "$((SECONDS-start))s" "could not set Open before preparing the clone (HTTP $code)"
    else
        run_all_caps_row "$row" opencode restricted-no-presets
    fi
    code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/settings/network-policy" -H 'Content-Type: application/json' --data-binary "@$NETWORK_POLICY_BACKUP_FILE" || true)
    if [[ "$code" != 200 ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'could not restore network policy settings'
    else
        rm -f "$NETWORK_POLICY_BACKUP_FILE"; NETWORK_POLICY_BACKUP_FILE=""
    fi
}

# Calls kubectl inside the agent container, with the agent's own service
# account, in its sandbox namespace. Passes stdin through for `create -f -`.
# Prints the output; the exit code is kubectl's.
guard_agent_kubectl() {
    local id=$1 pod=$2; shift 2
    kubectl exec -i -n "hive-$id" "$pod" -c agent -- kubectl -n "hive-$id-sandbox" "$@" 2>&1
}

guard_policy_yaml() {
    printf '{"apiVersion":"networking.k8s.io/v1","kind":"NetworkPolicy","metadata":{"name":"%s"},"spec":{"podSelector":{},"policyTypes":["%s"]}}\n' "$1" "$2"
}

# Prints the value of the sandbox namespace's egress-locked label.
guard_locked_label() {
    kubectl get namespace "hive-$1-sandbox" -o jsonpath='{.metadata.labels.agenthive\.io/egress-locked}' 2>/dev/null
}

# Checks the guard from inside agent $1. Prints nothing and returns 0 when
# every check has the expected result; otherwise prints the failed step.
check_sandbox_guard() {
    local id=$1 pod out label
    label=$(guard_locked_label "$id") || { printf 'label: could not read the sandbox namespace'; return 1; }
    [[ "$label" == true ]] || { printf 'label: egress-locked is "%s", want "true"' "$label"; return 1; }
    pod=$(kubectl get pods -n "hive-$id" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null) || pod=""
    [[ -n "$pod" ]] || { printf 'agent pod not found'; return 1; }

    if out=$(guard_policy_yaml smoke-egress Egress | guard_agent_kubectl "$id" "$pod" create -f -); then
        printf 'egress create: was accepted, must be refused'; return 1
    elif [[ "$out" != *'AgentHive manages outbound traffic'* ]]; then
        printf 'egress create: failed for another reason: %.200s' "${out//$'\n'/ }"; return 1
    fi
    if out=$(guard_agent_kubectl "$id" "$pod" delete networkpolicy default-deny-egress </dev/null); then
        printf 'managed delete: was accepted, must be refused'; return 1
    elif [[ "$out" != *'AgentHive manages this NetworkPolicy'* ]]; then
        printf 'managed delete: failed for another reason: %.200s' "${out//$'\n'/ }"; return 1
    fi
    if ! out=$(guard_policy_yaml smoke-ingress Ingress | guard_agent_kubectl "$id" "$pod" create -f -); then
        printf 'ingress create: %.200s' "${out//$'\n'/ }"; return 1
    fi
    if ! out=$(guard_agent_kubectl "$id" "$pod" delete networkpolicy smoke-ingress </dev/null); then
        printf 'ingress delete: %.200s' "${out//$'\n'/ }"; return 1
    fi
}

run_restricted_sandbox_guard_row() {
    local start=$SECONDS row=restricted-sandbox-guard response code payload instance id="" problem="" label="" i
    NETWORK_POLICY_BACKUP_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-network.XXXXXX")
    chmod 600 "$NETWORK_POLICY_BACKUP_FILE"
    if ! response=$(ah_curl_short "$AH/api/settings/network-policy"); then
        fail_row "$row" "$((SECONDS-start))s" 'could not read network policy settings'
        rm -f "$NETWORK_POLICY_BACKUP_FILE"; NETWORK_POLICY_BACKUP_FILE=""; return 0
    fi
    # The exact settings from before the row; cleanup() restores them too.
    jq '{mode,ingressFrom:(.ingressFrom // []),agentEgress}' <<<"$response" >"$NETWORK_POLICY_BACKUP_FILE"
    code=$(jq '.agentEgress="restricted"' "$NETWORK_POLICY_BACKUP_FILE" |
        ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/settings/network-policy" -H 'Content-Type: application/json' --data-binary @- || true)
    if [[ "$code" != 200 ]]; then
        problem="could not set Restricted (HTTP $code)"
    else
        payload=$(jq -n --arg name "$PREFIX-$row" '{name:$name,agentType:"opencode",capabilities:{toolbox:{},"k8s-sandbox":{}}}')
        if ! instance=$(create_instance "$payload"); then
            problem="create failed: $(create_failure_detail 'unknown create failure')"
        else
            id=$(jq -r '.spec.id' <<<"$instance")
            if ! check_health "$id"; then
                problem='health check failed'
            else
                problem=$(check_sandbox_guard "$id") || true
            fi
        fi
    fi

    code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/settings/network-policy" -H 'Content-Type: application/json' --data-binary "@$NETWORK_POLICY_BACKUP_FILE" || true)
    if [[ "$code" != 200 ]]; then
        # Keep the backup: cleanup() tries again and reports the file.
        problem="${problem:+$problem; }could not restore network policy settings (HTTP $code)"
    else
        rm -f "$NETWORK_POLICY_BACKUP_FILE"; NETWORK_POLICY_BACKUP_FILE=""
        if [[ -z "$problem" && "$(jq -r '.agentEgress // "open"' <<<"$response")" != restricted ]]; then
            for ((i = 0; i < GUARD_LABEL_TRIES; i++)); do
                label=$(guard_locked_label "$id") || label=unreadable
                [[ -z "$label" ]] && break
                sleep 2
            done
            [[ -z "$label" ]] || problem="label: egress-locked is still \"$label\" after the restore"
        fi
    fi

    cleanup_row_ids "$row" || true
    if [[ -n "$problem" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "$problem"
    else
        pass_row "$row" "$((SECONDS-start))s" 'egress create and managed delete refused, ingress create and delete work, label set and removed'
    fi
}

# Runs in the agent container of $1: one result per line, "variable web direct private".
egress_proxy_probe() {
    local id=$1 pod
    pod=$(kubectl get pods -n "hive-$id" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null) || pod=""
    [[ -n "$pod" ]] || { printf 'agent pod not found'; return 1; }
    kubectl exec -n "hive-$id" "$pod" -c agent -- sh -lc '
        code() { curl -s -m 10 -o /dev/null -w "%{http_code}" "$@" || true; }
        printf "%s %s %s %s" "$([ -n "$HTTPS_PROXY" ] && echo set || echo unset)" \
            "$(code https://github.com)" "$(code --noproxy "*" https://github.com)" "$(code http://10.255.255.1/)"' 2>&1
}

# Checks agent $1 on the proxy (on) or after it left the proxy (off). Prints
# nothing and returns 0 when everything is as expected, else what is wrong.
check_egress_proxy() {
    local id=$1 want=$2 got applied variable web direct private
    applied=$(ah_curl_short "$AH/api/instances/$id/network" | jq -r '.egressProxy.applied') || applied=unreadable
    [[ "$applied" == "$([[ "$want" == on ]] && echo true || echo false)" ]] || { printf '%s: egressProxy.applied is %s' "$want" "$applied"; return 1; }
    got=$(egress_proxy_probe "$id") || { printf '%s: %.200s' "$want" "${got//$'\n'/ }"; return 1; }
    read -r variable web direct private <<<"$got"
    if [[ "$want" == on ]]; then
        [[ "$variable" == set ]] || { printf 'on: HTTPS_PROXY is not set'; return 1; }
        [[ "$web" == 200 ]] || { printf 'on: web through the proxy: HTTP %s' "$web"; return 1; }
        [[ "$direct" == 000 ]] || { printf 'on: web without the proxy: HTTP %s, must be blocked' "$direct"; return 1; }
        [[ "$private" == 403 ]] || { printf 'on: private address: HTTP %s, want 403 from the proxy' "$private"; return 1; }
    else
        [[ "$variable" == unset ]] || { printf 'off: HTTPS_PROXY is still set'; return 1; }
        [[ "$direct" == 200 ]] || { printf 'off: web without the proxy: HTTP %s' "$direct"; return 1; }
    fi
}

run_egress_proxy_row() {
    local start=$SECONDS row=egress-proxy response code payload instance id="" problem=""
    if ! response=$(ah_curl_short "$AH/api/settings/network-policy"); then
        fail_row "$row" "$((SECONDS-start))s" 'could not read network policy settings'; return 0
    fi
    if [[ "$(jq -r '.egressProxy.installed // false' <<<"$response")" != true ]]; then
        skip_row "$row" 'the proxy is not installed (Helm value egressProxy.enabled)'; return 0
    fi
    NETWORK_POLICY_BACKUP_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-network.XXXXXX")
    chmod 600 "$NETWORK_POLICY_BACKUP_FILE"
    jq '{mode,ingressFrom:(.ingressFrom // []),agentEgress,egressProxyMode}' <<<"$response" >"$NETWORK_POLICY_BACKUP_FILE"
    # Optional: only the agent of this row uses the proxy. Open: the direct
    # check after the switch back needs no preset.
    code=$(jq '.egressProxyMode="optional" | .agentEgress="open"' "$NETWORK_POLICY_BACKUP_FILE" |
        ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/settings/network-policy" -H 'Content-Type: application/json' --data-binary @- || true)
    if [[ "$code" != 200 ]]; then
        problem="could not set the proxy mode Optional (HTTP $code)"
    else
        payload=$(jq -n --arg name "$PREFIX-$row" '{name:$name,agentType:"opencode",capabilities:{toolbox:{}},egressProxy:true}')
        if ! instance=$(create_instance "$payload"); then
            problem="create failed: $(create_failure_detail 'unknown create failure')"
        else
            id=$(jq -r '.spec.id' <<<"$instance")
            if ! check_health "$id"; then
                problem='health check failed'
            elif problem=$(check_egress_proxy "$id" on); then
                problem=$(egress_proxy_leave "$id") || true
            fi
        fi
    fi

    code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/settings/network-policy" -H 'Content-Type: application/json' --data-binary "@$NETWORK_POLICY_BACKUP_FILE" || true)
    if [[ "$code" != 200 ]]; then
        # Keep the backup: cleanup() tries again and reports the file.
        problem="${problem:+$problem; }could not restore network policy settings (HTTP $code)"
    else
        rm -f "$NETWORK_POLICY_BACKUP_FILE"; NETWORK_POLICY_BACKUP_FILE=""
    fi

    cleanup_row_ids "$row" || true
    if [[ -n "$problem" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "$problem"
    else
        pass_row "$row" "$((SECONDS-start))s" 'web through the proxy, direct access blocked, private address refused, direct again after the switch back'
    fi
}

# Takes agent $1 off the proxy with a restart and checks it.
egress_proxy_leave() {
    local id=$1 code i
    code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X PUT "$AH/api/instances/$id" -H 'Content-Type: application/json' --data-binary '{"egressProxy":false}' || true)
    [[ "$code" == 202 || "$code" == 200 ]] || { printf 'off: could not change the agent (HTTP %s)' "$code"; return 1; }
    code=$(ah_curl_wait -o /dev/null -w '%{http_code}' -X POST "$AH/api/instances/$id/restart" || true)
    [[ "$code" == 200 || "$code" == 202 ]] || { printf 'off: restart: HTTP %s' "$code"; return 1; }
    for ((i = 0; i < ${EGRESS_PROXY_TRIES:-60}; i++)); do
        kubectl get pods -n "hive-$id" -o json 2>/dev/null | jq -e '[.items[] | select(.metadata.deletionTimestamp == null) |
            select([.spec.containers[] | select(.name == "agent") | .env[]? | .name] | index("HTTPS_PROXY") | not) |
            select(any(.status.conditions[]?; .type == "Ready" and .status == "True"))] | length == 1' >/dev/null && break
        sleep 3
    done
    check_egress_proxy "$id" off
}

http_route_has_surface() {
    local route_json=$1 host=$2 parents_json=$3
    jq -e --arg host "$host" --argjson parents "$parents_json" '
        def same_parent($a; $b):
            $a.name==$b.name and
            (($a.namespace // "")==($b.namespace // "")) and
            (($a.sectionName // "")==($b.sectionName // ""));
        any(.items[]?;
            ((.spec.hostnames // [] | index($host)) != null) and
            ((.spec.parentRefs // []) as $actual | ($actual|length)>0 and
             ($actual|length)==($parents|length) and
             all($actual[]; . as $ref | any($parents[]; same_parent($ref;.))) and
             all($parents[]; . as $ref | any($actual[]; same_parent($ref;.)))))
    ' <<<"$route_json" >/dev/null 2>&1
}

first_controller_panic() {
    grep -m1 -E 'Observed a panic|panic:' <<<"$1" || true
}

count_controller_panics() {
    grep -Ec 'Observed a panic|panic:' <<<"$1" || true
}

panic_instance_id() {
    sed -n 's/.*"AgentInstance"={[^}]*"name"="\([^"]*\)".*/\1/p' <<<"$1"
}

classify_controller_panic() {
    local line=$1 own_ids=$2 id
    id=$(panic_instance_id "$line")
    if [[ -z "$id" ]]; then
        printf 'unknown'
    elif grep -Fxq -- "$id" <<<"$own_ids"; then
        printf 'own:%s' "$id"
    else
        printf 'other:%s' "$id"
    fi
}

first_controller_rbac_error() {
    # Match lines that contain both "Failed to watch" or "Failed to list" AND "is forbidden"
    grep -m1 -E 'Failed to (watch|list)' <<<"$1" | grep -m1 'is forbidden' || true
}

count_controller_rbac_errors() {
    grep -E 'Failed to (watch|list)' <<<"$1" | grep -c 'is forbidden' || true
}

pod_has_running_container() {
    local pods_json=$1 container=$2
    jq -e --arg container "$container" '
        any(.items[]?;
            any(.spec.containers[]?; .name==$container) and
            any(.status.containerStatuses[]?;
                .name==$container and (.ready == true or .state.running != null)))
    ' <<<"$pods_json" >/dev/null 2>&1
}

# check_pod_stable_health asserts every container and init container in the
# instance namespace is healthy: ready/completed, restartCount == 0, no
# CrashLoopBackOff.  Prints a detail string on failure.  Returns 0 on success.
# Optional $2 is a kubectl replacement function name (for self-tests).
#
# check_health is a thin wrapper that calls check_pod_stable_health and is
# used by every create row to verify pod health twice: once when phase=Running
# is first seen, and again just before cleanup.
check_health() {
    check_pod_stable_health "$1"
}

check_pod_stable_health() {
    # Two statements: bash expands every word of one `local` before it
    # assigns any, so "hive-$id" would read the caller's (unset) id.
    local id=$1 _kubectl_fn=${2:-kubectl} pods_json
    local namespace="hive-$id"
    pods_json=$($_kubectl_fn get pods -n "$namespace" -o json 2>/dev/null) || {
        printf 'could not list pods in %s' "$namespace"
        return 1
    }
    local violations
    violations=$(jq -r '
        [
            .items[]? |
            (.metadata.name) as $pod |
            # Init containers: must be terminated with reason Completed, restartCount 0
            ((.status.initContainerStatuses // []) | .[] |
                select(
                    (.state.terminated.reason // "") != "Completed" or
                    (.restartCount // 0) > 0
                ) |
                "init \(.name) in \($pod): reason=\(.state.terminated.reason // "unknown"), restarts=\(.restartCount // 0)") ,
            # Regular containers: must be ready, restartCount 0, no CrashLoopBackOff
            ((.status.containerStatuses // []) | .[] |
                select(
                    .ready != true or
                    (.restartCount // 0) > 0 or
                    (.state.waiting.reason // "") == "CrashLoopBackOff"
                ) |
                "container \(.name) in \($pod): ready=\(.ready // "false"), restarts=\(.restartCount // 0), waiting=\(.state.waiting.reason // "none")")
        ] | join("; ")
    ' <<<"$pods_json" 2>/dev/null || true)
    if [[ -n "$violations" ]]; then
        printf '%s' "$violations"
        return 1
    fi
    return 0
}

run_telegram_row() {
    local row=$1 start=$SECONDS cred_id instance id telegram_pod

    # Create a throwaway env credential with dummy Telegram values.
    local cred_name="${PREFIX}-telegram-cred"
    local cred_payload
    cred_payload=$(jq -n --arg name "$cred_name" \
        '{name:$name,kind:"env",envValues:{TELEGRAM_BOT_TOKEN:"smoke-test-token",TELEGRAM_CHAT_ID:"smoke-test-chat"}}')
    cred_id=$(ah_curl_wait -X POST "$AH/api/credentials" \
        -H 'Content-Type: application/json' --data-binary "$cred_payload" \
        2>/dev/null | jq -r '.id // empty')
    if [[ -z "$cred_id" ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'could not create Telegram env credential'
        cleanup_row_creds "$row"
        return 0
    fi
    register_cred_id "$cred_id"

    # Create an opencode agent with toolbox + telegram and the credential.
    local payload
    payload=$(jq -n --arg name "$PREFIX-$row" --arg cred "$cred_id" \
        '{name:$name,agentType:"opencode",capabilities:{toolbox:{},telegram:{}},envCredentialIds:[$cred]}')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" "$(create_failure_detail 'create, wait, or spec check failed')"
        cleanup_row_ids "$row"
        cleanup_row_creds "$row"
        return 0
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "initial health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        cleanup_row_creds "$row"
        return 0
    fi

    # Check the Telegram skill is mounted in the agent pod.
    telegram_pod=$(kubectl get pods -n "hive-$id" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)
    if [[ -n "$telegram_pod" ]]; then
        if ! kubectl exec -n "hive-$id" "$telegram_pod" -c agent -- sh -c \
            'test -d /home/opencode/.config/opencode/skills/telegram && echo ok' >/dev/null 2>&1; then
            fail_row "$row" "$((SECONDS-start))s" 'telegram skill directory not mounted in agent'
            cleanup_row_ids "$row"
            return 0
        fi
    fi

    pass_row "$row" "$((SECONDS-start))s" 'phase=Running, telegram skill mounted'
    cleanup_row_ids "$row"
    cleanup_row_creds "$row"
}

run_codeserver_row() {
    local row=$1 start=$SECONDS domain routing parent_refs payload instance id host route_type
    domain=$(ah_curl_short "$AH/api/settings/domain" | jq -r '.domain // empty' 2>/dev/null || true)
    if [[ -z "$domain" ]]; then
        skip_row "$row" 'no public routing configured'
        return 0
    fi
    routing=$(ah_curl_short "$AH/api/settings/routing" 2>/dev/null || true)
    route_type=$(jq -r '.type // empty' <<<"$routing" 2>/dev/null || true)
    if [[ "$route_type" == httpRoute ]]; then
        parent_refs=$(jq -c '.parentRefs // []' <<<"$routing")
        if [[ "$parent_refs" == '[]' ]]; then
            skip_row "$row" 'no public routing configured'
            return 0
        fi
    elif [[ "$route_type" != ingress ]]; then
        skip_row "$row" 'no public routing configured'
        return 0
    fi
    payload=$(jq -n --arg name "$PREFIX-$row" --arg host "$PREFIX-$row-ide.$domain" \
        '{name:$name,agentType:"opencode",capabilities:{toolbox:{},"code-server":{"ide":{"external":true,"host":$host}}}}')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" "$(create_failure_detail 'create, wait, or spec check failed')"
        cleanup_row_ids "$row"
        return 0
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "initial health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    host=$(jq -r '.codeServerUrl // empty' <<<"$instance" | sed -E 's#^https?://([^/:]+).*#\1#')
    if [[ -z "$host" || "$host" != *."$domain" ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'code-server public hostname missing or outside configured domain'
        cleanup_row_ids "$row"
        return 0
    fi
    local pods
    pods=$(kubectl get pods -n "hive-$id" -o json 2>/dev/null || true)
    if ! pod_has_running_container "$pods" code-server; then
        fail_row "$row" "$((SECONDS-start))s" 'code-server container not found in a pod'
        cleanup_row_ids "$row"
        return 0
    fi
    if [[ "$route_type" == httpRoute ]]; then
        local route
        route=$(kubectl get httproutes -n "hive-$id" -o json 2>/dev/null || true)
        if ! http_route_has_surface "$route" "$host" "$parent_refs"; then
            fail_row "$row" "$((SECONDS-start))s" 'HTTPRoute host or configured parentRefs missing'
            cleanup_row_ids "$row"
            return 0
        fi
    else
        local ingress
        ingress=$(kubectl get ingress -n "hive-$id" -o json 2>/dev/null || true)
        if ! jq -e --arg host "$host" 'any(.items[]?.spec.rules[]?; .host==$host)' <<<"$ingress" >/dev/null; then
            fail_row "$row" "$((SECONDS-start))s" 'Ingress host missing'
            cleanup_row_ids "$row"
            return 0
        fi
    fi
    if ! jq -e --arg host "$host" '.codeServerUrl | contains($host)' <<<"$instance" >/dev/null; then
        fail_row "$row" "$((SECONDS-start))s" 'API codeServerUrl does not contain configured host'
        cleanup_row_ids "$row"
        return 0
    fi
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "pre-cleanup health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    pass_row "$row" "$((SECONDS-start))s" 'phase=Running, code-server pod and public route verified'
    cleanup_row_ids "$row"
}

run_task_row() {
    local start=$SECONDS row=create-task llm_id payload instance task_status task_output
    llm_id=$(credential_id "$LLM_CREDENTIAL" env) || llm_id=""
    if [[ -z "$llm_id" ]]; then
        skip_row "$row" "LLM credential '$LLM_CREDENTIAL' not found"
        return 0
    fi
    # Check the credential has the required key (exact match, not substring).
    local env_keys has_key
    env_keys=$(ah_curl_short "$AH/api/credentials" | jq -r --arg id "$llm_id" \
        '[.[] | select(.id == $id) | .envKeys[]?] | join(",")' 2>/dev/null || true)
    has_key=false
    IFS=',' read -ra _key_arr <<<"$env_keys"
    for _k in "${_key_arr[@]}"; do
        if [[ "$_k" == "$LLM_KEY_ENV" ]]; then
            has_key=true
            break
        fi
    done
    if [[ "$has_key" != true ]]; then
        skip_row "$row" "credential '$LLM_CREDENTIAL' has keys: $env_keys (needs $LLM_KEY_ENV)"
        return 0
    fi
    # Read LLM settings from the API and attach them.
    local llm_base_url llm_models llm_settings
    llm_settings=$(ah_curl_short "$AH/api/settings/llm-endpoints" 2>/dev/null) || true
    if [[ -n "$llm_settings" && "$llm_settings" != "[]" && "$llm_settings" != "null" ]]; then
        llm_base_url=$(jq -r '.[0].baseUrl // empty' <<<"$llm_settings")
        llm_models=$(jq -c '.[0].models // []' <<<"$llm_settings")
    fi
    if [[ -z "$llm_base_url" ]]; then
        skip_row "$row" 'no LLM endpoint configured in settings'
        return 0
    fi
    # If the env key is not LLM_API_KEY, we need to pass opencodeConfigJson
   # directly (opencode_config.go:282 hardcodes {env:LLM_API_KEY}).
   # Key: do NOT set llmBaseUrl/llmModels/llmSetDefault when using
   # opencodeConfigJson, because the server's useLLM check (line 57)
   # triggers mergeLLMProviderBlock which overwrites our apiKey.
    local payload=""
    if [[ "$LLM_KEY_ENV" == "LLM_API_KEY" ]]; then
        payload=$(jq -n --arg name "$PREFIX-task" --arg llm "$llm_id" --arg base "$llm_base_url" --argjson models "$llm_models" \
            '{name:$name,agentType:"opencode",mode:"task",taskInstructions:"List files in /workspace",envCredentialIds:[$llm],llmBaseUrl:$base,llmModels:$models,llmSetDefault:true,customSkills:["smoke-custom"]}')
    else
        local models_obj
        models_obj=$(printf '%s' "$llm_models" | jq -c 'reduce .[] as $m ({}; . + {($m):{}})')
        local config_json
        config_json=$(jq -cn --arg base "$llm_base_url" --argjson models "$models_obj" --arg key_env "$LLM_KEY_ENV" \
            '{provider:{"llm":{"npm":"@ai-sdk/openai-compatible","name":"LLM gateway","options":{"baseURL":$base,"apiKey":"{env:\($key_env)}"},"models":$models}}}')
        payload=$(jq -n --arg name "$PREFIX-task" --arg llm "$llm_id" --arg cfg "$config_json" \
            '{name:$name,agentType:"opencode",mode:"task",taskInstructions:"List files in /workspace",envCredentialIds:[$llm],opencodeConfigJson:$cfg,customSkills:["smoke-custom"]}')
    fi
    if ! instance=$(create_instance "$payload" 360); then
        local phase inst_id
        phase=$(jq -r '.phase // empty' <<<"${instance:-"{}"}")
        inst_id=$(jq -r '.spec.id // empty' <<<"${instance:-"{}"}")
        if [[ -n "$inst_id" ]]; then
            task_output=$(ah_curl_short "$AH/api/instances/$inst_id" | jq -r '.spec.taskOutput // ""' 2>/dev/null || true)
        fi
        if [[ "$phase" == Failed || "$phase" == Degraded ]]; then
            # Check task output for LLM connection/auth error to decide SKIP vs FAIL.
            if [[ "$task_output" == *"connection"* || "$task_output" == *"auth"* || "$task_output" == *"unavailable"* || "$task_output" == *"401"* || "$task_output" == *"403"* ]]; then
                skip_row "$row" "task failed: LLM connection/auth error (see task output)"
            else
                fail_row "$row" "$((SECONDS-start))s" "task failed; $(create_failure_detail 'phase failure')"
            fi
            cleanup_row_ids "$row"
            return 0
        fi
        skip_row "$row" 'task mode did not reach completion; LLM endpoint may be unavailable'
        cleanup_row_ids "$row"
        return 0
    fi
    local id
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "initial health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    # For task mode, poll until Succeeded (create_instance may return on Running).
    local elapsed=0
    while ((elapsed < 300)); do
        instance=$(ah_curl_short "$AH/api/instances/$id") || break
        task_status=$(jq -r '.spec.taskStatus // empty' <<<"$instance")
        if [[ "$task_status" == Succeeded ]]; then
            break
        fi
        if [[ "$task_status" == Failed || "$task_status" == Error ]]; then
            task_output=$(jq -r '.spec.taskOutput // ""' <<<"$instance")
            local diagnostic_summary
            diagnostic_summary=$(capture_failure_diagnostics "$id") || diagnostic_summary='diagnostics unavailable'
            if [[ "$task_output" == *"connection"* || "$task_output" == *"auth"* || "$task_output" == *"unavailable"* || "$task_output" == *"401"* || "$task_output" == *"403"* ]]; then
                skip_row "$row" "task failed: LLM connection/auth error"
            else
                fail_row "$row" "$((SECONDS-start))s" "taskStatus=$task_status; $diagnostic_summary"
            fi
            cleanup_row_ids "$row"
            return 0
        fi
        sleep 5
        elapsed=$((elapsed + 5))
    done
    task_output=$(jq -r '.spec.taskOutput // empty' <<<"$instance")
    if [[ "$task_status" != Succeeded || -z "$task_output" ]]; then
        skip_row "$row" "taskStatus=$task_status; output: ${task_output:0:120}"
        cleanup_row_ids "$row"
        return 0
    fi
    local task_pod task_skill_detail task_workload
    task_workload=$(jq -r '.spec.workloadName // empty' <<<"$instance")
    task_pod=$(kubectl get pods -n "hive-$id" -l "app=${task_workload}-task" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)
    if [[ -z "$task_pod" ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'task succeeded but task pod was unavailable for skill check'
        cleanup_row_ids "$row"
        return 0
    fi
    if ! task_skill_detail=$(check_task_skill_mounts "$id" "$task_pod"); then
        fail_row "$row" "$((SECONDS-start))s" "task skill mount check failed: $task_skill_detail"
        cleanup_row_ids "$row"
        return 0
    fi
    pass_row "$row" "$((SECONDS-start))s" "task succeeded with output, $task_skill_detail"
    cleanup_row_ids "$row"
}

run_edit_restart() {
    local start=$SECONDS payload instance id old_uid new_uid row=edit-restart
    payload=$(jq -n --arg name "$PREFIX-$row" '{name:$name,agentType:"opencode"}')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" "$(create_failure_detail 'create failed')"
        cleanup_row_ids "$row"
        return 0
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "initial health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi

    # Record the pod UID before edit.
    local workload
    workload=$(jq -r '.spec.workloadName // empty' <<<"$instance")
    old_uid=$(kubectl get pod -n "hive-$id" "${workload}-0" -o jsonpath='{.metadata.uid}' 2>/dev/null || true)

    # Edit: set resourceLimitsMemory.
    local http_code
    http_code=$(ah_curl_wait -o "${TMPDIR:-/tmp}/ah-edit-$$.json" -w '%{http_code}' \
        -X PUT "$AH/api/instances/$id?wait=true" \
        -H 'Content-Type: application/json' -d '{"resourceLimitsMemory":"3Gi"}')
    if [[ "$http_code" != 200 ]]; then
        fail_row "$row" "$((SECONDS-start))s" "edit returned $http_code"
        cleanup_row_ids "$row"
        return 0
    fi

    # Assert spec reflects the change (review point 8).
    local post_edit
    post_edit=$(cat "${TMPDIR:-/tmp}/ah-edit-$$.json")
    rm -f "${TMPDIR:-/tmp}/ah-edit-$$.json"
    local spec_mem
    spec_mem=$(jq -r '.spec.resourceLimitsMemory // empty' <<<"$post_edit")
    if [[ "$spec_mem" != "3Gi" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "spec.resourceLimitsMemory=$spec_mem, want 3Gi"
        cleanup_row_ids "$row"
        return 0
    fi

    # Restart.
    http_code=$(ah_curl_wait -o "${TMPDIR:-/tmp}/ah-restart-$$.json" -w '%{http_code}' \
        -X POST "$AH/api/instances/$id/restart?wait=true" \
        -H 'Content-Type: application/json')
    if [[ "$http_code" != 200 ]]; then
        fail_row "$row" "$((SECONDS-start))s" "restart returned $http_code"
        cleanup_row_ids "$row"
        return 0
    fi
    rm -f "${TMPDIR:-/tmp}/ah-restart-$$.json"

    # Poll until Running and restartPending is false (review point 8).
    local elapsed=0 inst restart_pending
    while ((elapsed < 600)); do
        inst=$(ah_curl_short "$AH/api/instances/$id") || { fail_row "$row" "$((SECONDS-start))s" 'poll failed'; cleanup_row_ids "$row"; return 0; }
        restart_pending=$(jq -r '.restartPending | tostring' <<<"$inst")
        # restartPending drops to false as soon as the restart is accepted,
        # while the old pod may still be Running: also wait for the pod to be
        # replaced (new UID) and for the API to stop reporting "restarting".
        new_uid=$(kubectl get pod -n "hive-$id" "${workload}-0" -o jsonpath='{.metadata.uid}' 2>/dev/null || true)
        if [[ $(jq -r '.phase' <<<"$inst") == Running && "$restart_pending" == "false" &&
              $(jq -r '.restarting | tostring' <<<"$inst") != "true" &&
              -n "$new_uid" && "$new_uid" != "$old_uid" ]]; then
            break
        fi
        sleep 5
        elapsed=$((elapsed + 5))
    done
    if [[ "$restart_pending" != "false" ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'restartPending still true after timeout'
        cleanup_row_ids "$row"
        return 0
    fi

    # Assert pod UID changed (review point 8).
    if [[ -z "$new_uid" || "$old_uid" == "$new_uid" ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'pod UID did not change after restart'
        cleanup_row_ids "$row"
        return 0
    fi

    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "pre-cleanup health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    pass_row "$row" "$((SECONDS-start))s" 'edit applied (3Gi), restart done, pod UID changed'
    cleanup_row_ids "$row"
}

run_stop_start() {
    local start=$SECONDS payload instance id row=stop-start sandbox_ns
    # Create opencode with buildkit + sandbox
    payload=$(jq -n --arg name "$PREFIX-$row" '{name:$name,agentType:"opencode",capabilities:{toolbox:{},buildkit:{},"k8s-sandbox":{}}}')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" "$(create_failure_detail 'create failed')"
        cleanup_row_ids "$row"
        return 0
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "initial health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    sandbox_ns="hive-$id-sandbox"

    # Put a Deployment (replicas 2) and a bare Pod into the sandbox. The
    # sandbox namespace enforces PodSecurity "restricted", so both need a
    # compliant securityContext.
    local sc='{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"runAsNonRoot":true,"runAsUser":65534,"seccompProfile":{"type":"RuntimeDefault"}}'
    jq -n --argjson sc "$sc" '{apiVersion:"apps/v1",kind:"Deployment",metadata:{name:"web"},spec:{replicas:2,selector:{matchLabels:{app:"web"}},template:{metadata:{labels:{app:"web"}},spec:{containers:[{name:"web",image:"busybox:1.36",command:["sh","-c","sleep infinity"],securityContext:$sc}]}}}}' |
        kubectl -n "$sandbox_ns" apply -f - >/dev/null 2>&1 || true
    jq -n --argjson sc "$sc" '{apiVersion:"v1",kind:"Pod",metadata:{name:"debug-pod"},spec:{containers:[{name:"debug",image:"busybox:1.36",command:["sh","-c","sleep infinity"],securityContext:$sc}]}}' |
        kubectl -n "$sandbox_ns" apply -f - >/dev/null 2>&1 || true
    local ns_agent="hive-$id" ns_build="hive-$id-build"

    # stop-preview
    local preview
    preview=$(ah_curl_short "$AH/api/instances/$id/stop-preview") || true
    local preview_ns
    preview_ns=$(jq -r '.sandboxNamespace // empty' <<<"$preview")
    if [[ "$preview_ns" != "$sandbox_ns" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "stop-preview sandboxNamespace=$preview_ns, want $sandbox_ns"
        cleanup_row_ids "$row"
        return 0
    fi

    # Stop
    local http_code
    http_code=$(ah_curl_short -X POST "$AH/api/instances/$id/stop" -w '%{http_code}' -o /dev/null -H 'Content-Type: application/json') || http_code=000
    if [[ "$http_code" != "202" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "stop returned $http_code"
        cleanup_row_ids "$row"
        return 0
    fi

    # Poll until Stopped
    local elapsed=0 phase
    while ((elapsed < 300)); do
        phase=$(ah_curl_short "$AH/api/instances/$id" | jq -r '.phase // empty') || true
        if [[ "$phase" == "Stopped" ]]; then
            break
        fi
        sleep 5
        elapsed=$((elapsed + 5))
    done
    if [[ "$phase" != "Stopped" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "phase=$phase, want Stopped"
        cleanup_row_ids "$row"
        return 0
    fi

    # Assert sandbox Deployment replicas are 0
    local web_replicas
    web_replicas=$(kubectl get deploy web -n "$sandbox_ns" -o jsonpath='{.spec.replicas}' 2>/dev/null || echo "missing")
    if [[ "$web_replicas" != "0" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "web replicas=$web_replicas, want 0"
        cleanup_row_ids "$row"
        return 0
    fi

    # Assert the agent StatefulSet and buildkitd are scaled to 0 too
    local agent_replicas bk_replicas
    agent_replicas=$(kubectl -n "$ns_agent" get statefulset -o jsonpath='{.items[*].spec.replicas}' 2>/dev/null || echo missing)
    bk_replicas=$(kubectl -n "$ns_build" get deployment -o jsonpath='{.items[*].spec.replicas}' 2>/dev/null || echo missing)
    if [[ "$agent_replicas" != "0" || "$bk_replicas" != "0" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "agent replicas=$agent_replicas buildkitd replicas=$bk_replicas, want 0/0"
        cleanup_row_ids "$row"
        return 0
    fi

    # Assert bare Pod still running
    local pod_phase
    pod_phase=$(kubectl get pod debug-pod -n "$sandbox_ns" -o jsonpath='{.status.phase}' 2>/dev/null || echo "missing")
    if [[ "$pod_phase" == "missing" ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'bare Pod debug-pod missing (should keep running)'
        cleanup_row_ids "$row"
        return 0
    fi

    # Start
    http_code=$(ah_curl_short -X POST "$AH/api/instances/$id/start" -w '%{http_code}' -o /dev/null -H 'Content-Type: application/json') || http_code=000
    if [[ "$http_code" != "202" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "start returned $http_code"
        cleanup_row_ids "$row"
        return 0
    fi

    # Poll until Running
    elapsed=0
    while ((elapsed < 300)); do
        phase=$(ah_curl_short "$AH/api/instances/$id" | jq -r '.phase // empty') || true
        if [[ "$phase" == "Running" ]]; then
            break
        fi
        sleep 5
        elapsed=$((elapsed + 5))
    done
    if [[ "$phase" != "Running" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "phase after start=$phase, want Running"
        cleanup_row_ids "$row"
        return 0
    fi

    # Assert sandbox Deployment replicas restored to 2
    web_replicas=$(kubectl get deploy web -n "$sandbox_ns" -o jsonpath='{.spec.replicas}' 2>/dev/null || echo "missing")
    if [[ "$web_replicas" != "2" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "web replicas after start=$web_replicas, want 2"
        cleanup_row_ids "$row"
        return 0
    fi

    agent_replicas=$(kubectl -n "$ns_agent" get statefulset -o jsonpath='{.items[*].spec.replicas}' 2>/dev/null || echo missing)
    bk_replicas=$(kubectl -n "$ns_build" get deployment -o jsonpath='{.items[*].spec.replicas}' 2>/dev/null || echo missing)
    if [[ "$agent_replicas" != "1" || "$bk_replicas" != "1" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "after start: agent replicas=$agent_replicas buildkitd replicas=$bk_replicas, want 1/1"
        cleanup_row_ids "$row"
        return 0
    fi

    if ! check_health "$id"; then
        fail_row "$row" "$((SECONDS-start))s" "pre-cleanup health check failed: $(check_health "$id" 2>&1 || true)"
        cleanup_row_ids "$row"
        return 0
    fi
    pass_row "$row" "$((SECONDS-start))s" 'stop-preview OK; Stopped with agent, buildkitd and sandbox Deployment at 0, bare Pod kept; Started with all restored (sandbox 2)'
    cleanup_row_ids "$row"
}

manifest_resources() {
    awk '
        /^kind: / { kind=$2 }
        /^  name: / { name=$2; if (kind != "") print kind "/" name }
    ' "$1" | sort -u
}

# select_prev_tag returns the highest stable v* tag strictly below the
# running AgentHive version (review point 6). For sha-* dev builds,
# reads the chart version from the local Chart.yaml and picks the tag
# below that, so the re-render actually changes the chart version.
select_prev_tag() {
    local running=$1
    # Strip leading "v" to get the numeric version.
    local running_ver="${running#v}"
    # For sha-* dev builds there is no version to compare against: the
    # upgrade source users actually have is the latest stable release, so
    # use that. (Chart versions only change in release PRs, so a dev build
    # and the last release usually share the same chart version.)
    if [[ "$running_ver" == sha-* ]]; then
        git -C "$(dirname "$0")/.." fetch --tags >/dev/null 2>&1 || true
        git -C "$(dirname "$0")/.." tag --list 'v[0-9]*' --sort=-v:refname | grep -v -- '-rc' | head -n 1
        return 0
    fi
    # Remove rc suffixes.
    running_ver=$(printf '%s' "$running_ver" | sed -E 's/-rc\.[0-9]+$//')
    # Fetch tags and find the highest stable v* strictly below running_ver.
    git -C "$(dirname "$0")/.." fetch --tags >/dev/null 2>&1 || true
    git -C "$(dirname "$0")/.." tag --list 'v[0-9]*' --sort=-v:refname | \
        while IFS= read -r tag; do
            # Skip RC tags by checking the original tag name.
            [[ "$tag" == *"-rc"* ]] && continue
            local tag_ver="${tag#v}"
            tag_ver=$(printf '%s' "$tag_ver" | sed -E 's/-rc\.[0-9]+$//')
            if [[ "$tag_ver" != "$running_ver" ]]; then
                printf '%s' "$tag"
                return 0
            fi
        done
}

run_upgrade_rerender() {
    local start=$SECONDS row=upgrade-rerender prev=${PREV_TAG:-} tree ids=()
    local agent payload instance id release ns status
    local -a agent_order=(opencode claude codex)
    local old_manifest old_values new_manifest
    local pruned_count=0 pruned_kinds="" identical_count=0 prev_only_count=0

    if [[ -z "$prev" ]]; then
        # Review point 6: select highest stable v* below running version.
        local running_ver
        running_ver=$(ah_curl_short "$AH/api/version" | jq -r '.version // empty')
        prev=$(select_prev_tag "$running_ver")
    fi
    if [[ -z "$prev" ]]; then
        skip_row "$row" 'no previous release tag available'
        return 0
    fi

    tree=$(mktemp -d "${TMPDIR:-/tmp}/release-smoke-tree.XXXXXX")
    rmdir "$tree"
    if ! git -C "$(dirname "$0")/.." worktree add "$tree" "$prev" >/dev/null 2>&1; then
        skip_row "$row" "could not check out $prev"
        return 0
    fi

    local ssh_id
    ssh_id=$(credential_id "$SSH_CREDENTIAL" ssh) || ssh_id=""
    if [[ -z "$ssh_id" ]]; then
        git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
        skip_row "$row" 'SSH credential unavailable'
        return 0
    fi

    for agent in opencode claude codex; do
        payload=$(jq -n --arg name "$PREFIX-upgrade-$agent" --arg agent "$agent" --arg ssh "$ssh_id" \
            '{name:$name,agentType:$agent,repos:[{url:"git@github.com:vadimzharov/agenthive.git"}],sshCredentialId:$ssh,customSkills:["smoke-custom"],capabilities:{toolbox:{}}}')
        if [[ "$agent" == opencode ]]; then
            payload=$(jq '.capabilities.buildkit = {}' <<<"$payload")
        fi
        if ! instance=$(create_instance "$payload"); then
            fail_row "$row" "$((SECONDS-start))s" "create $agent: $(create_failure_detail 'create or spec verification failed')"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi
        ids+=("$(jq -r '.spec.id' <<<"$instance")")
    done

    # Health check on all created agents
    for id in "${ids[@]}"; do
        if ! check_health "$id"; then
            fail_row "$row" "$((SECONDS-start))s" "initial health check failed for $id: $(check_health "$id" 2>&1 || true)"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi
    done

    local helm_args=()

    for id in "${ids[@]}"; do
        release="hive-$id"
        ns="hive-$id"
        old_manifest=$(mktemp)
        old_values=$(mktemp)
        new_manifest=$(mktemp)
        chmod 600 "$old_manifest" "$old_values" "$new_manifest"

        # Save current manifest and user values only (review point 6: no --all).
        helm get manifest "$release" -n "$ns" >"$old_manifest" || {
            fail_row "$row" "$((SECONDS-start))s" "could not get manifest for $release"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        }
        helm get values "$release" -n "$ns" -o yaml >"$old_values" || {
            fail_row "$row" "$((SECONDS-start))s" "could not get values for $release"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        }

        # Record the pre-re-render revision.
        local rev_before rev_mid rev_after mid_manifest
        rev_before=$(helm history "$release" -n "$ns" -o json 2>/dev/null | jq -r '.[-1].revision // 0' || echo 0)

        # The previous chart uses volumeClaimTemplates. Its shape cannot be
        # patched onto a current standalone-PVC StatefulSet. Orphan-delete
        # the StatefulSet first so this row exercises a previous-chart render
        # while preserving the running pod and its claims.
        local sts_json old_upgrade_log sts_name
        sts_json=$(kubectl get statefulsets -n "$ns" -l agenthive.io/role=agent -o json)
        sts_name=$(jq -r '.items[0].metadata.name // empty' <<<"$sts_json")
        sts_json=$(jq '.items[0] // {}' <<<"$sts_json")
        if [[ -z "$sts_name" ]]; then
            fail_row "$row" "$((SECONDS-start))s" "agent StatefulSet missing for $release"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi
        # Only a pre-v0.7.0 previous chart renders claim templates; from
        # v0.7.0 on, both charts use standalone PVCs and the previous chart
        # applies on top of the current StatefulSet directly.
        local prev_has_vct=false
        if helm template "$release" "$tree/charts/agenthive-instance" -n "$ns" -f "$old_values" 2>/dev/null | grep -q 'volumeClaimTemplates:'; then
            prev_has_vct=true
        fi
        if [[ $(jq '.spec.volumeClaimTemplates | length' <<<"$sts_json") == 0 && $prev_has_vct == true ]]; then
            # Confirm and capture the original immutable-field failure on this
            # test agent, then prepare the orphaned recreation for the row.
            old_upgrade_log=$(mktemp); chmod 600 "$old_upgrade_log"
            if helm upgrade "${helm_args[@]}" "$release" "$tree/charts/agenthive-instance" -n "$ns" -f "$old_values" > /dev/null 2>"$old_upgrade_log"; then
                rm -f "$old_upgrade_log"
                fail_row "$row" "$((SECONDS-start))s" "old-chart upgrade unexpectedly accepted claim templates for $release"
                rm -f "$old_manifest" "$old_values" "$new_manifest"
                git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
                return 0
            fi
            if ! grep -qi 'volumeClaimTemplates\|Forbidden' "$old_upgrade_log"; then
                local err_tail
                err_tail=$(tail -n 5 "$old_upgrade_log" | tr '\n' ' ' | cut -c1-300)
                rm -f "$old_upgrade_log"
                fail_row "$row" "$((SECONDS-start))s" "old-chart failure was not the expected immutable StatefulSet error: $err_tail"
                rm -f "$old_manifest" "$old_values" "$new_manifest"
                git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
                return 0
            fi
            rm -f "$old_upgrade_log"
            kubectl delete statefulset "$sts_name" -n "$ns" --cascade=orphan >/dev/null
        fi

        # Re-render with previous chart and preserve stderr for useful,
        # secret-free failure details.
        old_upgrade_log=$(mktemp); chmod 600 "$old_upgrade_log"
        if ! helm upgrade "${helm_args[@]}" "$release" "$tree/charts/agenthive-instance" -n "$ns" -f "$old_values" >/dev/null 2>"$old_upgrade_log"; then
            local err_tail
            err_tail=$(tail -n 5 "$old_upgrade_log" | tr '\n' ' ' | cut -c1-300)
            fail_row "$row" "$((SECONDS-start))s" "helm upgrade with old chart failed for $release: $err_tail"
            rm -f "$old_upgrade_log" "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi
        rm -f "$old_upgrade_log"

        # Assert the previous chart was really applied: a new, deployed
        # revision. (Chart *versions* can't be compared: a dev build and the
        # last release usually share one.) Keep that revision's manifest:
        # it's what an agent rendered by the previous release looks like.
        rev_mid=$(helm history "$release" -n "$ns" -o json 2>/dev/null | jq -r '.[-1].revision // 0' || echo 0)
        if ((rev_mid <= rev_before)) || [[ $(helm status "$release" -n "$ns" -o json | jq -r '.info.status') != deployed ]]; then
            fail_row "$row" "$((SECONDS-start))s" "previous chart not applied to $release (revision $rev_before -> $rev_mid)"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi
        mid_manifest=$(mktemp); chmod 600 "$mid_manifest"
        helm get manifest "$release" -n "$ns" >"$mid_manifest"

        # Trigger Update via API (re-renders with current chart).
        local update_http
        update_http=$(ah_curl_wait -o /dev/null -w '%{http_code}' \
            -X POST "$AH/api/instances/$id/update?wait=true" \
            -H 'Content-Type: application/json')
        if [[ "$update_http" != 200 ]]; then
            fail_row "$row" "$((SECONDS-start))s" "Update returned $update_http for $release"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi

        # The API Update must migrate the previous-chart claim templates
        # back to standalone claims, while preserving the live mounts.
        instance=$(ah_curl_short "$AH/api/instances/$id") || instance="{}"
        if ! jq -e '[.steps[]?.name] | index("Migrate volumes") != null' <<<"$instance" >/dev/null; then
            fail_row "$row" "$((SECONDS-start))s" "Migrate volumes step missing after Update for $release"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi
        local migrated_sts mounts manifest_claims
        migrated_sts=$(kubectl get statefulset "$sts_name" -n "$ns" -o json)
        if [[ $(jq '.spec.volumeClaimTemplates | length' <<<"$migrated_sts") != 0 ]]; then
            fail_row "$row" "$((SECONDS-start))s" "StatefulSet still has claim templates after migration for $release"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi
        mounts=$(jq -r '[.spec.template.spec.volumes[] | select(.persistentVolumeClaim) | .persistentVolumeClaim.claimName] | sort | join(",")' <<<"$migrated_sts")
        manifest_claims=$(helm get manifest "$release" -n "$ns" | awk '
            /^kind: PersistentVolumeClaim$/ { pvc=1; next }
            /^kind:/ { pvc=0 }
            pvc && /^  name:/ { sub(/^  name: */, ""); print; pvc=0 }
        ' | sort | paste -sd, -)
        local missing_mounts
        missing_mounts=$(comm -23 \
            <(tr ',' '\n' <<<"$mounts" | sort -u) \
            <(tr ',' '\n' <<<"$manifest_claims" | sort -u) | paste -sd, -)
        if [[ -z "$mounts" || -n "$missing_mounts" ]]; then
            fail_row "$row" "$((SECONDS-start))s" "StatefulSet PVC mounts missing from the Helm manifest for $release: $missing_mounts"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi

        # Verify status and phase.
        status=$(helm status "$release" -n "$ns" -o json | jq -r '.info.status')
        instance=$(ah_curl_short "$AH/api/instances/$id") || {
            fail_row "$row" "$((SECONDS-start))s" "could not GET instance after update"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        }
        # BuildKit restarts asynchronously after the Helm re-render. During
        # that short window the API reports Degraded with "running, not ready
        # yet" even though Helm is deployed; wait for that specific transient
        # readiness state before asserting the final phase below.
        instance=$(wait_buildkit_ready "$id" "$instance") || {
            fail_row "$row" "$((SECONDS-start))s" "could not GET instance while BuildKit became ready"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        }
        if [[ "$status" != deployed || $(jq -r '.phase' <<<"$instance") != Running || -n $(jq -r '.applyError // empty' <<<"$instance") ]]; then
            fail_row "$row" "$((SECONDS-start))s" "$release status=$status phase=$(jq -r '.phase' <<<"$instance")"
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi

        # Assert the API Update re-rendered: another new revision.
        rev_after=$(helm history "$release" -n "$ns" -o json 2>/dev/null | jq -r '.[-1].revision // 0' || echo 0)
        if ((rev_after <= rev_mid)); then
            fail_row "$row" "$((SECONDS-start))s" "API Update did not re-render $release (revision $rev_mid -> $rev_after)"
            rm -f "$old_manifest" "$old_values" "$new_manifest" "$mid_manifest"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi

        # Prune check.
        helm get manifest "$release" -n "$ns" >"$new_manifest"
        local old_set new_set resource kind name
        # Compare the previous chart's objects (mid) with the current ones:
        # anything only the previous chart had must be gone (#305's
        # leftover buildkitd).
        old_set=$(manifest_resources "$mid_manifest")
        new_set=$(manifest_resources "$new_manifest")
        if cmp -s "$mid_manifest" "$new_manifest"; then identical_count=$((identical_count + 1)); fi
        while IFS= read -r resource; do
            [[ -n "$resource" ]] || continue
            kind=${resource%%/*}
            name=${resource#*/}
            if ! grep -Fxq "$resource" <<<"$new_set"; then
                prev_only_count=$((prev_only_count + 1))
                if kubectl get "$kind" "$name" -n "$ns" >/dev/null 2>&1; then
                    pruned_count=$((pruned_count + 1))
                    pruned_kinds="$pruned_kinds $resource"
                fi
            fi
        done <<<"$old_set"

        rm -f "$old_manifest" "$old_values" "$new_manifest" "$mid_manifest"
    done

    git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true

    if ((pruned_count > 0)); then
        fail_row "$row" "$((SECONDS-start))s" "$pruned_count pruned objects remain:$pruned_kinds"
        return 0
    fi

    local note=""
    ((identical_count == 3)) && note="; no rendered difference between $prev and current for these agents"
    # Pre-cleanup health check on all agents
    local idx=0 skill_detail
    for id in "${ids[@]}"; do
        if ! check_health "$id"; then
            fail_row "$row" "$((SECONDS-start))s" "pre-cleanup health check failed for $id: $(check_health "$id" 2>&1 || true)"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi
        if ! skill_detail=$(check_loaded_skills "$id" "${agent_order[$idx]}" "$(ah_curl_short "$AH/api/instances/$id" | jq -r '.spec.workloadName // empty')"); then
            fail_row "$row" "$((SECONDS-start))s" "skill load check failed for ${agent_order[$idx]}: $skill_detail"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 0
        fi
        idx=$((idx + 1))
    done
    pass_row "$row" "$((SECONDS-start))s" "3 agents re-rendered ($prev -> current, 2 new revisions each); $prev_only_count previous-only objects, all gone$note"
}

update_all_owned() {
    local instances=$1 prefix=$2
    jq -e --arg prefix "$prefix" '
        [.[] | select(.updateAvailable != null)] as $outdated |
        all($outdated[]; (.spec.name | startswith($prefix + "-")))
    ' <<<"$instances" >/dev/null
}

run_update_all() {
    local start=$SECONDS instances foreign response
    instances=$(ah_curl_short "$AH/api/instances") || { fail_row update-all "$((SECONDS-start))s" 'could not list instances'; return 0; }
    if ! update_all_owned "$instances" "$PREFIX"; then
        foreign=$(jq -r --arg prefix "$PREFIX" '[.[] | select(.updateAvailable != null) | select(.spec.name | startswith($prefix + "-") | not) | .spec.name] | join(", ")' <<<"$instances")
        skip_row update-all "foreign outdated instances: $foreign"
        return 0
    fi
    response=$(ah_curl_wait -X POST "$AH/api/instances/update-all" -H 'Content-Type: application/json') || { fail_row update-all "$((SECONDS-start))s" 'update-all request failed'; return 0; }
    if [[ $(jq -r '.errors // 0' <<<"$response") != 0 ]]; then
        fail_row update-all "$((SECONDS-start))s" 'one or more updates failed'
        return 0
    fi
    pass_row update-all "$((SECONDS-start))s" 'all outdated instances belong to this run and updated'
}

run_auth_rows() {
    local mode=$1 actual role start=$SECONDS
    actual=$(ah_curl_short "$AH/api/auth/config" | jq -r '.mode')
    if [[ "$actual" != "$mode" ]]; then
        skip_row "auth-$mode" "auth mode is $actual"
        return 0
    fi
    if [[ "$mode" == none ]]; then
        role=$(ah_curl_short "$AH/api/auth/me" | jq -r '.role')
        if [[ "$role" != admin ]]; then
            fail_row auth-none "$((SECONDS-start))s" "role is $role"
            return 0
        fi
    fi
    pass_row "auth-$mode" "$((SECONDS-start))s" "auth mode $mode confirmed"
}

# run_delete_row explicitly deletes instances this run created and verifies
# both namespaces and instance records are gone (review point 7).
run_delete_row() {
    local start=$SECONDS row=delete ids_to_delete=() id ns suffix attempt

    # Collect IDs from the state file: ids and, after a two-phase upgrade,
    # the recoverIds kept from a failed pre-upgrade.
    while IFS= read -r id; do
        [[ -n "$id" ]] || continue
        ids_to_delete+=("$id")
    done < <(jq -r '((.ids // []) + (.recoverIds // []))[]' "$STATE_PATH" 2>/dev/null || true)

    if ((${#ids_to_delete[@]} == 0)); then
        local payload instance_json
        payload=$(jq -n --arg name "$PREFIX-delete-check" '{name:$name,agentType:"opencode"}')
        CURRENT_ROW=$row
        if ! instance_json=$(create_instance "$payload"); then
            fail_row "$row" "$((SECONDS-start))s" "could not create tracked deletion-check instance: $(create_failure_detail 'create failed')"
            return 0
        fi
        id=$(jq -r '.spec.id' <<<"$instance_json")
        ids_to_delete+=("$id")
    fi

    # Validate the entire state before the first DELETE. This fails closed
    # for stale, duplicated, missing, or foreign IDs.
    local ids_json instance
    ids_json=$(printf '%s\n' "${ids_to_delete[@]}" | jq -R -s 'split("\n") | map(select(length > 0))')
    instance=$(ah_curl_short "$AH/api/instances" 2>/dev/null) || {
        fail_row "$row" "$((SECONDS-start))s" 'could not list instances to validate deletion state'
        return 0
    }
    if ! validate_delete_targets "$ids_json" "$instance" "$PREFIX"; then
        fail_row "$row" "$((SECONDS-start))s" 'state contains duplicate, absent, ambiguous, or foreign IDs; no records were deleted'
        return 0
    fi

    # Delete each instance via API (never kubectl delete). Retain IDs
    # that fail verification so the final cleanup() trap can retry them.
    for id in "${ids_to_delete[@]}"; do
        local http_code
        http_code=$(ah_curl_wait -o /dev/null -w '%{http_code}' \
            -X DELETE "$AH/api/instances/$id?confirm=true&wait=true")
        if [[ "$http_code" != 204 && "$http_code" != 404 ]]; then
            delete_failed+=("$id")
            fail_row "$row" "$((SECONDS-start))s" "DELETE $id returned $http_code"
            return 0
        fi
    done

    # Wait for namespaces to disappear.
    local all_gone=true
    for id in "${ids_to_delete[@]}"; do
        for suffix in '' '-build' '-sandbox'; do
            ns="hive-${id}${suffix}"
            attempt=0
            while ((attempt < 30)); do
                if ! kubectl get namespace "$ns" >/dev/null 2>&1; then
                    break
                fi
                sleep 2
                attempt=$((attempt + 1))
            done
            if kubectl get namespace "$ns" >/dev/null 2>&1; then
                fail_row "$row" "$((SECONDS-start))s" "namespace $ns still exists after timeout"
                all_gone=false
                break 2
            fi
        done
    done

    # Also verify no instance record with the run prefix remains (review round 2, point 2).
    # Poll GET /api/instances until none of the run's IDs is listed (timeout).
    if $all_gone; then
        _delete_record_lister() {
            ah_curl_short "$AH/api/instances" | jq -r --arg prefix "$PREFIX-" \
                '[.[] | select(.spec.name | startswith($prefix)) | .spec.name] | join(",")' 2>/dev/null || true
        }
        if ! wait_records_gone _delete_record_lister "$DELETE_RECORD_TIMEOUT" 2; then
            fail_row "$row" "$((SECONDS-start))s" 'leftover instance records after timeout'
            all_gone=false
        fi
    fi

    if $all_gone; then
        for id in "${ids_to_delete[@]}"; do
            unregister_id "$id"
        done
        pass_row "$row" "$((SECONDS-start))s" "${#ids_to_delete[@]} instances deleted, namespaces gone, no leftover records"
    fi
}

validate_delete_targets() {
    local ids_json=$1 instances_json=$2 prefix=$3
    jq -e --argjson ids "$ids_json" --argjson instances "$instances_json" --arg prefix "$prefix-" '
      ($ids | unique | length) == ($ids | length) and
      all($ids[]; . as $id |
        ([$instances[] | select(.spec.id == $id)]) as $matches |
        ($matches | length) == 1 and ($matches[0].spec.name | startswith($prefix)))
    ' >/dev/null <<<"{}"
}

# run_empty_settings_row clears fleet settings (k8sSandbox.* and capability.*),
# creates a sandbox and capability instance to verify defaults apply, then
# restores settings. Must run serially — never alongside other create rows.
run_empty_settings_row() {
    local start=$SECONDS row=create-empty-settings
    local backup_file removed_keys_file sandbox_id registry_id

    backup_file=$(mktemp "${TMPDIR:-/tmp}/release-smoke-backup.XXXXXX")
    chmod 600 "$backup_file"
    removed_keys_file=$(mktemp "${TMPDIR:-/tmp}/release-smoke-removed-keys.XXXXXX")
    chmod 600 "$removed_keys_file"

    # Backup agent-settings .data
    if ! kubectl -n "$NAMESPACE" get cm agent-settings -o json | jq .data >"$backup_file" 2>/dev/null; then
        fail_row "$row" "$((SECONDS-start))s" 'could not backup agent-settings ConfigMap'
        rm -f "$backup_file" "$removed_keys_file"
        return 0
    fi

    # Compute keys to remove: k8sSandbox.* and capability.<id>.* (excluding harness.labels.*)
    # backup_file contains the .data object directly (kubectl | jq .data).
    local keys_to_remove
    keys_to_remove=$(jq -r 'keys[]' "$backup_file" | grep -E '^(k8sSandbox\.|capability\.[^.]+\.)' | grep -v '^harness\.labels\.' || true)
    if [[ -z "$keys_to_remove" ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'no fleet settings keys found to remove'
        rm -f "$backup_file" "$removed_keys_file"
        return 0
    fi
    printf '%s\n' "$keys_to_remove" >"$removed_keys_file"

    # Print key names only (never values)
    printf 'Removing fleet settings keys:\n' >&2
    printf '%s\n' "$keys_to_remove" >&2

    # Remove keys via JSON merge patch (set to null removes them)
    local remove_patch
    remove_patch=$(jq -R -s '
        split("\n") | map(select(length > 0)) |
        reduce .[] as $key ({}; . + {($key): null})
    ' "$removed_keys_file")

    if ! kubectl -n "$NAMESPACE" patch cm agent-settings --type merge \
        -p "{\"data\":$remove_patch}" >/dev/null 2>&1; then
        fail_row "$row" "$((SECONDS-start))s" 'could not remove fleet settings keys'
        _restore_settings || true
        rm -f "$backup_file" "$removed_keys_file"
        return 0
    fi

    # Register with global state so cleanup() can restore on EXIT/INT/TERM.
    SETTINGS_BACKUP_FILE="$backup_file"
    SETTINGS_REMOVED_KEYS_FILE="$removed_keys_file"

    # --- Create sandbox instance ---
    local sandbox_payload sandbox_instance
    sandbox_payload=$(jq -n --arg name "$PREFIX-$row-sandbox" \
        '{name:$name,agentType:"opencode",capabilities:{toolbox:{},"k8s-sandbox":{}}}')
    if ! sandbox_instance=$(create_instance "$sandbox_payload"); then
        fail_row "$row" "$((SECONDS-start))s" "sandbox create failed: $(create_failure_detail 'unknown create failure')"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi
    sandbox_id=$(jq -r '.spec.id' <<<"$sandbox_instance")
    if ! check_health "$sandbox_id"; then
        fail_row "$row" "$((SECONDS-start))s" "sandbox initial health check failed: $(check_health "$sandbox_id" 2>&1 || true)"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi

    # Check sandbox namespace PSA label
    local sandbox_psa
    sandbox_psa=$(kubectl get namespace "hive-$sandbox_id-sandbox" -o jsonpath='{.metadata.labels.pod-security\.kubernetes\.io/enforce}' 2>/dev/null || true)
    if [[ "$sandbox_psa" != "restricted" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "sandbox namespace PSA=$sandbox_psa, want restricted (<no value>)"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi

    # Check sandbox ResourceQuota defaults
    local rq_pods
    rq_pods=$(kubectl get resourcequota agent-sandbox-quota -n "hive-$sandbox_id-sandbox" -o jsonpath='{.spec.hard.pods}' 2>/dev/null || true)
    if [[ "$rq_pods" != "10" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "sandbox ResourceQuota pods=$rq_pods, want 10"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi

    # --- Create registry instance (capability with fleet defaults) ---
    local registry_payload registry_instance
    registry_payload=$(jq -n --arg name "$PREFIX-$row-registry" \
        '{name:$name,agentType:"opencode",capabilities:{toolbox:{},registry:{}}}')
    if ! registry_instance=$(create_instance "$registry_payload"); then
        fail_row "$row" "$((SECONDS-start))s" "registry create failed: $(create_failure_detail 'unknown create failure')"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi
    registry_id=$(jq -r '.spec.id' <<<"$registry_instance")
    if ! check_health "$registry_id"; then
        fail_row "$row" "$((SECONDS-start))s" "registry initial health check failed: $(check_health "$registry_id" 2>&1 || true)"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi

    # Check registry namespace exists
    if ! kubectl get namespace "hive-$registry_id-registry" >/dev/null 2>&1; then
        fail_row "$row" "$((SECONDS-start))s" 'registry namespace missing'
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi

    # --- Update sandbox (re-render), verify label unchanged ---
    local update_http inst_psa_after
    update_http=$(ah_curl_wait -o /dev/null -w '%{http_code}' \
        -X POST "$AH/api/instances/$sandbox_id/update?wait=true" \
        -H 'Content-Type: application/json') || true
    if [[ "$update_http" != "200" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "sandbox update returned $update_http"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi

    inst_psa_after=$(kubectl get namespace "hive-$sandbox_id-sandbox" -o jsonpath='{.metadata.labels.pod-security\.kubernetes\.io/enforce}' 2>/dev/null || true)
    if [[ "$inst_psa_after" != "restricted" ]]; then
        fail_row "$row" "$((SECONDS-start))s" "sandbox PSA after update=$inst_psa_after, want restricted"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi

    # Restore settings (merge patch puts back exactly the removed keys)
    if ! _restore_settings; then
        fail_row "$row" "$((SECONDS-start))s" 'could not restore agent-settings (backup kept, see stderr)'
        cleanup_row_ids "$row"
        _keep_settings_backup "$SETTINGS_BACKUP_FILE" "$SETTINGS_REMOVED_KEYS_FILE"
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi

    # Verify every removed key is back with its old value (checksums only;
    # keys AgentHive wrote meanwhile don't matter). On a mismatch keep the
    # backup so it can be restored by hand.
    if ! _settings_restored "$SETTINGS_BACKUP_FILE" "$SETTINGS_REMOVED_KEYS_FILE"; then
        fail_row "$row" "$((SECONDS-start))s" 'agent-settings not restored (backup kept, see stderr)'
        cleanup_row_ids "$row"
        _keep_settings_backup "$SETTINGS_BACKUP_FILE" "$SETTINGS_REMOVED_KEYS_FILE"
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi

    if ! check_health "$sandbox_id"; then
        fail_row "$row" "$((SECONDS-start))s" "sandbox pre-cleanup health check failed: $(check_health "$sandbox_id" 2>&1 || true)"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi
    if ! check_health "$registry_id"; then
        fail_row "$row" "$((SECONDS-start))s" "registry pre-cleanup health check failed: $(check_health "$registry_id" 2>&1 || true)"
        cleanup_row_ids "$row"
        _finish_settings_restore || true
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        return 0
    fi
    pass_row "$row" "$((SECONDS-start))s" 'sandbox PSA=restricted, quota pods=10, registry OK, update+restart OK, settings restored (removed keys back, checksum match)'
    rm -f "$SETTINGS_BACKUP_FILE" "$SETTINGS_REMOVED_KEYS_FILE"
    SETTINGS_BACKUP_FILE=""
    SETTINGS_REMOVED_KEYS_FILE=""
}

run_row() {
    local row_name="$1" browser=false row_started_at run_started_seconds=$SECONDS panic_log panic_line result_count own_ids classification id own_panic=false notes="" row_result
    local -A noted_other_ids=()
    row_started_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    result_count=${#RESULTS[@]}
    [[ "$row_name" == *-on ]] && browser=true
    case "$row_name" in
        create-opencode-browser-off|create-opencode-browser-on) create_repo_row "$row_name" opencode "$browser" ;;
        create-claude-browser-off|create-claude-browser-on) create_repo_row "$row_name" claude "$browser" ;;
        create-codex-browser-off|create-codex-browser-on) create_repo_row "$row_name" codex "$browser" ;;
        create-pi-browser-off|create-pi-browser-on) create_repo_row "$row_name" pi "$browser" ;;
        create-opencode-headless-on) create_headless_row "$row_name" opencode ;;
        create-claude-headless-on) create_headless_row "$row_name" claude ;;
        create-codex-headless-on) create_headless_row "$row_name" codex ;;
        create-buildkit) run_capability_row "$row_name" buildkit ;;
        create-sandbox) run_capability_row "$row_name" k8s-sandbox ;;
        create-codeserver) run_codeserver_row "$row_name" ;;
         create-terminal) run_capability_row "$row_name" terminal ;;
         create-registry) run_capability_row "$row_name" registry ;;
         create-web-share) run_capability_row "$row_name" web-share ;;
          create-telegram) run_telegram_row "$row_name" ;;
         create-opencode-all-caps) run_all_caps_row "$row_name" opencode ;;
         create-claude-all-caps) run_all_caps_row "$row_name" claude ;;
         create-codex-all-caps) run_all_caps_row "$row_name" codex ;;
        create-task) run_task_row ;;
        edit-restart) run_edit_restart ;;
        stop-start) run_stop_start ;;
        create-empty-settings) run_empty_settings_row ;;
        restricted-no-presets) run_restricted_no_presets_row ;;
        restricted-sandbox-guard) run_restricted_sandbox_guard_row ;;
        egress-proxy) run_egress_proxy_row ;;
        upgrade-rerender) run_upgrade_rerender ;;
        update-all) run_update_all ;;
        auth-none) run_auth_rows none ;;
        auth-local) run_auth_rows local ;;
        delete) run_delete_row ;;
        *) die "unknown row: $row_name" ;;
    esac

    # Attribute controller panics to the row that triggered them. Log access
    # failures are included in the row detail but do not change its result.
    panic_log=$(kubectl -n "$NAMESPACE" logs deploy/agenthive --since-time="$row_started_at" 2>&1) || {
        if ((${#RESULTS[@]} > result_count)); then
            RESULTS[$(( ${#RESULTS[@]} - 1 ))]="${RESULTS[$(( ${#RESULTS[@]} - 1 ))]::-2}; controller logs unavailable |"
        fi
        panic_log=""
    }
    own_ids=""
    if [[ -f "$STATE_PATH-row-$row_name.ids" ]]; then
        own_ids=$(<"$STATE_PATH-row-$row_name.ids")
    fi
    while IFS= read -r panic_line; do
        [[ -n "$panic_line" ]] || continue
        CONTROLLER_PANIC_COUNT=$((CONTROLLER_PANIC_COUNT + 1))
        id=$(panic_instance_id "$panic_line")
        if [[ -n "$id" ]]; then CONTROLLER_PANIC_IDS["$id"]=1; fi
        classification=$(classify_controller_panic "$panic_line" "$own_ids")
        case "$classification" in
            own:*|unknown) own_panic=true ;;
            other:*)
                id=${classification#other:}
                if [[ -z "${noted_other_ids[$id]+x}" ]]; then
                    notes+="; controller panicked for another instance $id"
                    noted_other_ids["$id"]=1
                fi
                ;;
        esac
    done < <(grep -E 'Observed a panic|panic:' <<<"$panic_log" || true)

    # Also scan for RBAC errors (forbidden watch/list from reflectors).
    rbac_count=$(count_controller_rbac_errors "$panic_log")
    if ((rbac_count > 0)); then
        CONTROLLER_RBAC_COUNT=$((CONTROLLER_RBAC_COUNT + rbac_count))
        if [[ -z "$CONTROLLER_RBAC_FIRST_LINE" ]]; then
            raw_line=$(first_controller_rbac_error "$panic_log")
            # Redact anything that looks like a hostname (domain.tld, host:port)
            # before cutting: the table is pasted into GitHub.
            raw_line=$(sed -E 's/[a-z0-9-]+(\.[a-z0-9-]+)*\.[a-z]{2,}(:[0-9]+)?/[host]/g' <<<"$raw_line")
            CONTROLLER_RBAC_FIRST_LINE=$(printf '%.200s' "$raw_line")
        fi
    fi
    if [[ -n "$notes" ]] && ((${#RESULTS[@]} > result_count)); then
        RESULTS[$(( ${#RESULTS[@]} - 1 ))]="${RESULTS[$(( ${#RESULTS[@]} - 1 ))]% |}${notes} |"
    fi
    if $own_panic && ((${#RESULTS[@]} > result_count)); then
        [[ "${RESULTS[$(( ${#RESULTS[@]} - 1 ))]}" == *'| FAIL |'* ]] || FAILURES=$((FAILURES + 1))
        row_result=${RESULTS[$(( ${#RESULTS[@]} - 1 ))]}
        RESULTS[$(( ${#RESULTS[@]} - 1 ))]="${row_result/| PASS |/| FAIL |}"
        RESULTS[$(( ${#RESULTS[@]} - 1 ))]="${RESULTS[$(( ${#RESULTS[@]} - 1 ))]% |}; controller panic attributed to row |"
    fi
    rm -f "$STATE_PATH-row-$row_name.ids"
}

append_controller_panic_summary() {
    local ids="" id
    for id in "${!CONTROLLER_PANIC_IDS[@]}"; do ids+="${id},"; done
    ids=${ids%,}
    if ((CONTROLLER_PANIC_COUNT == 0)); then
        pass_row controller-panics - '0 panics'
    else
        fail_row controller-panics - "$CONTROLLER_PANIC_COUNT panics; instance IDs: ${ids:-unknown}"
    fi
}

controller_snapshot_from_json() {
    jq -cer '[.items[]? | select(.metadata.deletionTimestamp == null) | select(any(.status.containerStatuses[]?; .name == "agenthive")) | {
        name:.metadata.name,uid:.metadata.uid,
        created:.metadata.creationTimestamp,
        restartCount:([.status.containerStatuses[] | select(.name == "agenthive")][0].restartCount // 0),
        lastReason:([.status.containerStatuses[] | select(.name == "agenthive")][0].lastState.terminated.reason // "unknown"),
        lastExitCode:([.status.containerStatuses[] | select(.name == "agenthive")][0].lastState.terminated.exitCode // "unknown")
    }] | sort_by(.created) | last // empty' <<<"$1"
}

capture_controller_snapshot() {
    local pods
    pods=$(kubectl -n "$NAMESPACE" get pods -l app=agenthive -o json 2>/dev/null) || return 1
    controller_snapshot_from_json "$pods"
}

append_controller_restarts_summary() {
    local start_name start_uid start_count end_name end_uid end_count restarts reason exit_code
    if [[ -z "$CONTROLLER_START_SNAPSHOT" || -z "$CONTROLLER_END_SNAPSHOT" ]]; then
        fail_row controller-restarts - 'could not read AgentHive pod at run start or end'
        return
    fi
    start_name=$(jq -r '.name' <<<"$CONTROLLER_START_SNAPSHOT")
    start_uid=$(jq -r '.uid' <<<"$CONTROLLER_START_SNAPSHOT")
    start_count=$(jq -r '.restartCount' <<<"$CONTROLLER_START_SNAPSHOT")
    end_name=$(jq -r '.name' <<<"$CONTROLLER_END_SNAPSHOT")
    end_uid=$(jq -r '.uid' <<<"$CONTROLLER_END_SNAPSHOT")
    end_count=$(jq -r '.restartCount' <<<"$CONTROLLER_END_SNAPSHOT")
    if [[ "$start_uid" != "$end_uid" ]]; then
        fail_row controller-restarts - "pod replaced ($start_name → $end_name)"
    elif [[ "$start_count" == "$end_count" ]]; then
        pass_row controller-restarts - '0 restarts'
    else
        restarts=$((end_count - start_count))
        ((restarts < 0)) && restarts=$((0 - restarts))
        reason=$(jq -r '.lastReason' <<<"$CONTROLLER_END_SNAPSHOT")
        exit_code=$(jq -r '.lastExitCode' <<<"$CONTROLLER_END_SNAPSHOT")
        fail_row controller-restarts - "$restarts restart(s); last termination $reason (exit code $exit_code)"
    fi
}

append_controller_rbac_summary() {
    if ((CONTROLLER_RBAC_COUNT == 0)); then
        pass_row controller-rbac - '0 forbidden watch/list errors'
    else
        fail_row controller-rbac - "$CONTROLLER_RBAC_COUNT forbidden watch/list errors; first: ${CONTROLLER_RBAC_FIRST_LINE}"
    fi
}

# ---- Self-tests ----

run_self_test() {
    local count=0 _st_fails=0
    CREATE_FAILURE_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-create-failure.XXXXXX")
    chmod 600 "$CREATE_FAILURE_FILE"
    assert_eq() {
        [[ "$2" == "$3" ]] || { printf 'FAIL %s: expected <%s>, got <%s>\n' "$1" "$2" "$3"; _st_fails=$((_st_fails + 1)); return 1; }
        printf 'PASS %s\n' "$1"
        count=$((count + 1))
    }
    selftest_fail() {
        printf 'FAIL %s\n' "$1"
        _st_fails=$((_st_fails + 1))
    }

    # A restarted forward keeps the same endpoint and updates the one PID file
    # consumed by cleanup. Use a fake kubectl that stays alive without a cluster.
    local _pf_dir _pf_old_path _pf_pid_1 _pf_pid_2 _pf_port _pf_lock_exists
    _pf_dir=$(mktemp -d "${TMPDIR:-/tmp}/release-smoke-pf-test.XXXXXX")
    _pf_old_path=$PATH
    cat >"$_pf_dir/kubectl" <<'EOF'
#!/bin/sh
exec sleep 60
EOF
    chmod +x "$_pf_dir/kubectl"
    PATH="$_pf_dir:$PATH"
    PF_PID_FILE="$_pf_dir/pid"
    LOCAL_PORT=$(python3 -c 'import socket;s=socket.socket();s.bind(("",0));print(s.getsockname()[1]);s.close()')
    AH="http://127.0.0.1:$LOCAL_PORT"
    KUBECONFIG_PATH="$_pf_dir/config"
    start_port_forward && _pf_pid_1=$(<"$PF_PID_FILE") || _pf_pid_1=""
    start_port_forward && _pf_pid_2=$(<"$PF_PID_FILE") || _pf_pid_2=""
    _pf_port=${AH##*:}
    assert_eq 'port-forward restart reuses local port and PID file' "$_pf_dir/pid:$LOCAL_PORT:true" \
        "$PF_PID_FILE:$_pf_port:$([[ -n "$_pf_pid_2" && "$_pf_pid_1" != "$_pf_pid_2" ]] && echo true || echo false)"
    stop_port_forward
    _pf_lock_exists=false
    [[ -e "$_pf_dir/pid.lock" ]] && _pf_lock_exists=true
    assert_eq 'port-forward cleanup removes lock file' false "$_pf_lock_exists"
    PATH=$_pf_old_path
    rm -rf "$_pf_dir"

    # GET retries after a missing response, while an HTTP error is final.
    local _curl_calls=0 _curl_value _curl_state _restart_state
    _curl_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-curl-test.XXXXXX")
    _restart_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-restart-test.XXXXXX")
    printf '0' >"$_restart_state"
    curl() {
        _curl_calls=$(($(<"$_curl_state") + 1))
        printf '%s' "$_curl_calls" >"$_curl_state"
        if ((_curl_calls == 1)); then return 7; fi
        printf 'recovered'
    }
    start_port_forward() { printf '%s' "$(($(<"$_restart_state") + 1))" >"$_restart_state"; return 0; }
    _curl_value=$(ah_curl_short 'http://self-test.invalid/read') || _curl_value=failed
    assert_eq 'GET recovers after dead forward' 'recovered:2:1' "${_curl_value}:$(<"$_curl_state"):$(<"$_restart_state")"
    printf '0' >"$_curl_state"
    curl() { _curl_calls=$(($(<"$_curl_state") + 1)); printf '%s' "$_curl_calls" >"$_curl_state"; printf 'server error'; }
    _curl_value=$(ah_curl_short 'http://self-test.invalid/read') || _curl_value=failed
    assert_eq 'HTTP 500 is not retried' 'server error:1' "${_curl_value}:$(<"$_curl_state")"
    rm -f "$_curl_state"
    rm -f "$_restart_state"
    unset -f curl start_port_forward

    # Exercise curl's real stdout, -w, -o, -f, and reconnect behavior against
    # a tiny local HTTP server. The first request also proves recovery from a
    # refused connection when start_port_forward brings the server up.
    local _http_dir _http_port _http_pid _http_body _http_code _http_rc _http_create_state
    _http_dir=$(mktemp -d "${TMPDIR:-/tmp}/release-smoke-http-test.XXXXXX")
    cat >"$_http_dir/server.py" <<'PY'
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json, pathlib, sys

state = pathlib.Path(sys.argv[2])
class Handler(BaseHTTPRequestHandler):
    delete_calls = 0
    def log_message(self, *_): pass
    def do_GET(self):
        if self.path == "/healthz":
            self.send_response(200); self.end_headers(); self.wfile.write(b"ok"); return
        if self.path == "/body":
            self.send_response(200); self.end_headers(); self.wfile.write(b"payload"); return
        if self.path == "/error":
            self.send_response(500); self.end_headers(); self.wfile.write(b"error"); return
        if self.path == "/missing":
            self.send_response(404); self.end_headers(); self.wfile.write(b"missing"); return
        if self.path == "/api/instances":
            mode = state.read_text().split(":")[0]
            count = int(state.read_text().split(":")[1])
            items = [{"spec":{"id":"self-test-id","name":"test"}}] if mode == "accepted" and count else []
            body = json.dumps(items).encode(); self.send_response(200); self.end_headers(); self.wfile.write(body); return
        if self.path == "/api/instances/self-test-id":
            body = b'{"phase":"Running","spec":{"id":"self-test-id","name":"test"}}'
            self.send_response(200); self.end_headers(); self.wfile.write(body); return
        self.send_response(404); self.end_headers()
    def do_POST(self):
        mode, count = state.read_text().split(":")
        count = int(count) + 1
        state.write_text(f"{mode}:{count}")
        if count == 1:
            self.close_connection = True; return
        body = b'{"spec":{"id":"self-test-id","name":"test"}}'
        self.send_response(201); self.end_headers(); self.wfile.write(body)
    def do_DELETE(self):
        Handler.delete_calls += 1
        if Handler.delete_calls == 1:
            self.close_connection = True; return
        self.send_response(404); self.end_headers(); self.wfile.write(b"already deleted")
ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
PY
    _http_port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1]);s.close()')
    _http_pid="$_http_dir/server.pid"
    AH="http://127.0.0.1:$_http_port"
    printf 'accepted:0' >"$_http_dir/state"
    start_port_forward() {
        curl -fsS --max-time 1 "$AH/healthz" >/dev/null 2>&1 && return 0
        setsid python3 -u "$_http_dir/server.py" "$_http_port" "$_http_dir/state" >"$_http_dir/server.log" 2>&1 </dev/null &
        echo $! >"$_http_pid"
        sleep 0.2
    }
    _http_body=$(ah_curl_short "$AH/body") || _http_body=failed
    assert_eq 'real curl body output survives reconnect' payload "$_http_body"
    _http_code=$(ah_curl_short -o /dev/null -w '%{http_code}' "$AH/body") || _http_code=failed
    assert_eq 'real curl -w with -o is preserved' 200 "$_http_code"
    _http_code=$(ah_curl_short -w '%{http_code}' "$AH/body") || _http_code=failed
    assert_eq 'real curl -w without -o is preserved' payload200 "$_http_code"
    _http_code=$(ah_curl_short -w '%{http_code}' "$AH/error") || _http_code=failed
    assert_eq 'real HTTP 500 is not retried' error500 "$_http_code"
    _http_rc=0
    ah_curl_short -f "$AH/missing" >/dev/null 2>&1 || _http_rc=$?
    assert_eq 'real curl --fail 404 returns 22 without retry' 22 "$_http_rc"
    _http_body=$(ah_curl_short -X DELETE "$AH/delete") || _http_body=failed
    assert_eq 'DELETE retry preserves real response body without -w' 'already deleted' "$_http_body"
    kill "$(<"$_http_pid")" 2>/dev/null || true
    while curl -fsS --max-time 1 "$AH/healthz" >/dev/null 2>&1; do sleep 0.1; done
    _http_code=$(ah_curl_short -o /dev/null -w '%{http_code}' "$AH/body") || _http_code=failed
    assert_eq 'status read that recovers prints only the final status' 200 "$_http_code"
    # The restarted server drops the first DELETE again.
    _http_code=$(ah_curl_short -o /dev/null -w '%{http_code}' -X DELETE "$AH/delete") || _http_code=failed
    assert_eq 'DELETE retry prints only the final status' 404 "$_http_code"
    printf 'accepted:0' >"$_http_dir/state"
    _http_create_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-http-state.XXXXXX")
    printf '{"prefix":"test","ids":[]}\n' >"$_http_create_state"
    STATE_PATH=$_http_create_state
    CREATE_LOOKUP_TIMEOUT=2
    CREATE_FAILURE_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-http-create.XXXXXX")
    _http_rc=0
    _create_stdout=$(create_instance '{"name":"test"}') || _http_rc=$?
    assert_eq 'real API accepted lost create sends one POST and registers ID' '0:1:self-test-id' "$_http_rc:$(cut -d: -f2 "$_http_dir/state"):$(jq -r '.ids[-1]' "$STATE_PATH")"
    printf 'unaccepted:0' >"$_http_dir/state"
    printf '{"prefix":"test","ids":[]}\n' >"$_http_create_state"
    _http_rc=0
    _create_stdout=$(create_instance '{"name":"test"}') || _http_rc=$?
    assert_eq 'real API unaccepted lost create sends two POSTs' '0:2' "$_http_rc:$(cut -d: -f2 "$_http_dir/state")"
    kill "$(<"$_http_pid")" 2>/dev/null || true
    rm -f "$CREATE_FAILURE_FILE" "$_http_create_state" "$_http_create_state-row-create-test.ids"
    rm -rf "$_http_dir"
    CREATE_FAILURE_FILE=""
    STATE_PATH=""
    CURRENT_ROW=""
    CREATE_LOOKUP_TIMEOUT=60
    unset -f start_port_forward

    local pruned table filtered canned owned prev_tag

    valid_run_prefix '328-round-unique' && owned=yes || owned=no
    assert_eq 'issue run prefix format accepted' yes "$owned"
    valid_run_prefix '328-' && owned=yes || owned=no
    assert_eq 'incomplete run prefix rejected' no "$owned"
    local target_instances='[{"spec":{"id":"id-a","name":"328-run-create-a"}}]'
    validate_delete_targets '["id-a"]' "$target_instances" '328-run' && owned=yes || owned=no
    assert_eq 'delete guard accepts owned ID' yes "$owned"
    validate_delete_targets '["id-missing"]' "$target_instances" '328-run' && owned=yes || owned=no
    assert_eq 'delete guard rejects absent ID' no "$owned"
    validate_delete_targets '["id-a","id-a"]' "$target_instances" '328-run' && owned=yes || owned=no
    assert_eq 'delete guard rejects duplicate ID' no "$owned"
    validate_delete_targets '["id-a"]' '[{"spec":{"id":"id-a","name":"other-run-agent"}}]' '328-run' && owned=yes || owned=no
    assert_eq 'delete guard rejects foreign prefix' no "$owned"

    local route_ok
    route_ok='{"items":[{"spec":{"hostnames":["ide.example.test"],"parentRefs":[{"name":"gw","namespace":"gateway"}]}}]}'
    http_route_has_surface "$route_ok" ide.example.test '[{"name":"gw","namespace":"gateway"}]' && owned=yes || owned=no
    assert_eq 'HTTPRoute surface matches host and configured parent' yes "$owned"
    http_route_has_surface "$route_ok" ide.example.test '[{"name":"other","namespace":"gateway"}]' && owned=yes || owned=no
    assert_eq 'HTTPRoute surface rejects mismatched parent' no "$owned"
    http_route_has_surface "$route_ok" ide.example.test '[{"name":"gw","namespace":"gateway"},{"name":"extra","namespace":"gateway"}]' && owned=yes || owned=no
    assert_eq 'HTTPRoute surface rejects missing configured parent' no "$owned"
    assert_eq 'panic helper counts matching lines' '2' "$(count_controller_panics $'panic: boom\nObserved a panic in reconcile\n')"
    assert_eq 'panic helper returns first matching line' 'Observed a panic in reconcile' "$(first_controller_panic $'ok\nObserved a panic in reconcile\n')"
    assert_eq 'panic helper ignores normal logs' '' "$(first_controller_panic 'normal reconcile')"
    local panic_own panic_other panic_unknown
    panic_own='2026/11/28 controller-runtime: "msg"="Observed a panic" "AgentInstance"={"name"="inst-own"}'
    panic_other='2026/11/28 controller-runtime: "msg"="Observed a panic" "AgentInstance"={"name"="inst-other"}'
    panic_unknown='panic: boom without an instance'
    assert_eq 'own instance panic is attributed to row' own:inst-own "$(classify_controller_panic "$panic_own" 'inst-own')"
    assert_eq 'other instance panic is only noted' other:inst-other "$(classify_controller_panic "$panic_other" 'inst-own')"
    assert_eq 'panic without instance is attributed to row' unknown "$(classify_controller_panic "$panic_unknown" 'inst-own')"
    local rbac_log rbac_ok rbac_clean
    rbac_log=$'normal log line\nFailed to watch *v1.Namespace: namespaces is forbidden: User "system:serviceaccount:agenthive:agenthive" cannot watch resource "namespaces"\nmore normal lines'
    assert_eq 'RBAC helper counts forbidden watch errors' '1' "$(count_controller_rbac_errors "$rbac_log")"
    assert_eq 'RBAC helper returns first forbidden line' 'Failed to watch *v1.Namespace: namespaces is forbidden: User "system:serviceaccount:agenthive:agenthive" cannot watch resource "namespaces"' "$(first_controller_rbac_error "$rbac_log")"
    rbac_ok=$'Failed to list *v1.ConfigMap: configmaps is forbidden: User "x" cannot list'
    assert_eq 'RBAC helper counts forbidden list errors' '1' "$(count_controller_rbac_errors "$rbac_ok")"
    rbac_clean='normal reconcile loop'
    assert_eq 'RBAC helper ignores normal logs' '0' "$(count_controller_rbac_errors "$rbac_clean")"
    assert_eq 'RBAC helper first line empty for clean log' '' "$(first_controller_rbac_error "$rbac_clean")"
    local diag_summary
    diag_summary=$(format_diagnostic_summary $'Degraded: failed at 10.20.30.40 node.internal.example\nretry | later')
    assert_eq 'diagnostic summary removes newlines, pipes, IPv4s and dotted hosts' 'Degraded: failed at [ip] [host] retry later' "$diag_summary"
    diag_summary=$(format_diagnostic_summary "$(printf '%220s' '' | tr ' ' x)")
    assert_eq 'diagnostic summary truncates to 200 characters' '200' "${#diag_summary}"
    local pod_json
    pod_json='{"items":[{"spec":{"containers":[{"name":"agent"},{"name":"code-server"}]},"status":{"containerStatuses":[{"name":"agent"},{"name":"code-server","ready":true}]}}]}'
    pod_has_running_container "$pod_json" code-server && owned=yes || owned=no
    assert_eq 'ready code-server sidecar exists in a pod' yes "$owned"
    pod_has_running_container '{"items":[{"spec":{"containers":[{"name":"code-server"}]},"status":{"containerStatuses":[{"name":"code-server","ready":false,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}}]}' code-server && owned=yes || owned=no
    assert_eq 'not-ready code-server sidecar is rejected' no "$owned"
    pod_has_running_container '{"items":[{"spec":{"containers":[{"name":"agent"}]},"status":{"containerStatuses":[{"name":"agent"}]}}]}' code-server && owned=yes || owned=no
    assert_eq 'code-server sidecar missing from pod' no "$owned"

    # Test prune_difference.
    pruned=$(prune_difference $'Deployment/a\nServiceAccount/b' $'Deployment/a')
    assert_eq 'prune set difference' 'ServiceAccount/b' "$pruned"

    local skill_cms skill_expected codex_capture codex_actual skill_missing opencode_capture opencode_actual script_dir
    skill_cms='{"items":[{"metadata":{"name":"hive-id-skill-uploads"},"data":{"SKILL.md":"---\nname:   AgentHive uploads  \ndescription: built in\n---"}},{"metadata":{"name":"hive-id-skill-uploads-copy"},"data":{"SKILL.md":"---\nname: AgentHive uploads\ndescription: duplicate\n---"}},{"metadata":{"name":"hive-id-skill-smoke-custom"},"data":{"SKILL.md":"---\nname: smoke-custom\ndescription: custom\n---"}},{"metadata":{"name":"unrelated"},"data":{"SKILL.md":"name: ignored"}}]}'
    skill_expected=$(jq -c '{items:[.items[] | select(.metadata.name | startswith("hive-id-skill-"))]}' <<<"$skill_cms" | parse_skill_configmaps)
    assert_eq 'ConfigMap skill names are derived from mounted skill definitions' $'AgentHive uploads\nsmoke-custom' "$skill_expected"
    codex_capture='[{"type":"message","content":[{"type":"input_text","text":"### Available skills\n- AgentHive uploads: mounted skill (file: r0/uploads/SKILL.md)\n- codex-config: built-in skill (file: r0/codex-config/SKILL.md)\n- smoke-custom: mounted skill (file: r0/smoke-custom/SKILL.md)\n\nOther prompt text"}]}]'
    codex_actual=$(parse_codex_skills "$codex_capture")
    assert_eq 'Codex prompt-input parser extracts rendered skill names' $'AgentHive uploads\ncodex-config\nsmoke-custom' "$codex_actual"
    assert_eq 'Codex mounted-skill comparison ignores unrelated installed skills' $'AgentHive uploads\nsmoke-custom' "$(filter_expected_skills "$skill_expected" "$codex_actual")"
    script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
    codex_capture=$(cat "$script_dir/fixtures/release-smoke/codex-prompt-input-no-mounted-skills.json")
    codex_actual=$(parse_codex_skills "$codex_capture")
    skill_missing=$(prune_difference "$skill_expected" "$codex_actual")
    assert_eq 'captured Codex prompt-input without mounted skills fails expected-set comparison' $'AgentHive uploads\nsmoke-custom' "$skill_missing"
    opencode_capture='[{"name":"AgentHive uploads","location":"/home/opencode/.config/opencode/skills/uploads/SKILL.md"},{"name":"smoke-custom","location":"/home/opencode/.config/opencode/skills/smoke-custom/SKILL.md"},{"name":"customize-opencode","location":"<built-in>"}]'
    opencode_actual=$(parse_opencode_skills "$opencode_capture")
    assert_eq 'OpenCode v1 debug skill parser extracts registered names' $'AgentHive uploads\nsmoke-custom' "$opencode_actual"
    opencode_v2_capture='{"data":[{"id":"uploads","name":"AgentHive uploads","path":"/home/opencode/.config/opencode/skills/uploads/SKILL.md","content":""},{"id":"smoke-custom","name":"smoke-custom","path":"/home/opencode/.config/opencode/skills/smoke-custom/SKILL.md","content":""},{"id":"customize-opencode","name":"customize-opencode","path":"<built-in>","content":""}]}'
    opencode_actual=$(parse_opencode_skills "$opencode_v2_capture")
    assert_eq 'OpenCode v2 skill.list parser extracts mounted skill names' $'AgentHive uploads\nsmoke-custom' "$opencode_actual"
    skill_missing=$(prune_difference $'AgentHive uploads\nsmoke-custom\nunexpected' "$opencode_actual")
    assert_eq 'expected-vs-actual comparison detects unexpected CLI names' unexpected "$skill_missing"
    opencode_actual=$(parse_opencode_skills 'not-json')
    assert_eq 'invalid opencode debug output produces no names' '' "$opencode_actual"
    check_claude_skill_content smoke-custom $'---\nname: smoke-custom\ndescription: test\n---' && owned=yes || owned=no
    assert_eq 'Claude file fallback accepts readable non-empty matching frontmatter' yes "$owned"
    check_claude_skill_content smoke-custom $'---\nname: other\n---' && owned=yes || owned=no
    assert_eq 'Claude file fallback rejects mismatched frontmatter' no "$owned"
    check_claude_skill_content smoke-custom '' && owned=yes || owned=no
    assert_eq 'Claude file fallback rejects empty skill content' no "$owned"

    # Test result table renderer.
    RESULTS=()
    pass_row sample 2s clean
    table=$(render_results)
    [[ "$table" == *'| sample | PASS | 2s | clean |'* ]] && { printf 'PASS result table renderer\n'; count=$((count + 1)); } || selftest_fail 'result table renderer'

    # Test prefix cleanup filtering.
    filtered=$(printf '%s\n' rt-test-owned rt-test-other foreign | awk '$0 ~ /^rt-test-/ {print}')
    assert_eq 'prefix cleanup filtering' $'rt-test-owned\nrt-test-other' "$filtered"

    # Test Update-all ownership: rejects foreign outdated.
    canned='[{"spec":{"name":"rt-test-owned"},"updateAvailable":{}},{"spec":{"name":"foreign"},"updateAvailable":{}},{"spec":{"name":"rt-test-current"}}]'
    update_all_owned "$canned" rt-test && owned=yes || owned=no
    assert_eq 'Update-all ownership rejects foreign outdated' no "$owned"

    # Test Update-all ownership: accepts run-owned outdated.
    canned='[{"spec":{"name":"rt-test-owned"},"updateAvailable":{}}]'
    update_all_owned "$canned" rt-test && owned=yes || owned=no
    assert_eq 'Update-all ownership accepts run-owned outdated' yes "$owned"

    # Test recursive spec subset compare: enriched nested repos/capability data.
    canned='{"spec":{"agentType":"opencode","sshCredentialId":"abc123","repos":[{"url":"git@github.com:vadimzharov/agenthive.git","ref":"main","dir":""}]}}'
    local req_payload='{"name":"test","agentType":"opencode","sshCredentialId":"abc123","repos":[{"url":"git@github.com:vadimzharov/agenthive.git"}]}'
    check_spec_subset "$req_payload" "$canned" && { printf 'PASS spec subset compare with enriched repos\n'; count=$((count + 1)); } || selftest_fail 'spec subset compare with enriched repos'

    canned='{"spec":{"capabilities":{"browser":{"web":{"external":true,"host":"","service":{"port":9222,"name":"browser"}},"extra":true},"toolbox":{"delivery":"copy"}}}}'
    req_payload='{"name":"test","capabilities":{"browser":{"web":{"external":true,"service":{"port":9222}}},"toolbox":{}}}'
    check_spec_subset "$req_payload" "$canned" && { printf 'PASS recursive nested capability subset with API enrichment\n'; count=$((count + 1)); } || selftest_fail 'recursive nested capability subset with API enrichment'

    # Missing nested values and incorrect nested values must fail.
    canned='{"spec":{"capabilities":{"browser":{"web":{"external":true,"host":""}}}}}'
    req_payload='{"name":"test","capabilities":{"browser":{"web":{"external":true,"host":"","service":{"port":9222}}}}}'
    if check_spec_subset "$req_payload" "$canned"; then
        selftest_fail 'spec subset should reject missing nested setting'
    else
        printf 'PASS spec subset rejects missing nested setting\n'
        count=$((count + 1))
    fi
    canned='{"spec":{"capabilities":{"browser":{"web":{"external":true}}}}}'
    req_payload='{"name":"test","capabilities":{"browser":{"web":{"external":false}}}}'
    if check_spec_subset "$req_payload" "$canned"; then
        selftest_fail 'spec subset should reject incorrect nested setting'
    else
        printf 'PASS spec subset rejects incorrect nested setting\n'
        count=$((count + 1))
    fi

    # Exercise the same command-substitution boundary used by matrix rows.
    local _create_mode _create_stdout _create_detail _diagnostic_called
    AH=http://self-test.invalid
    local _create_state
    _create_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-create-state.XXXXXX")
    printf '{"prefix":"test","ids":[]}\n' >"$_create_state"
    STATE_PATH=$_create_state
    CURRENT_ROW=create-test
    CREATE_FAILURE_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-create-failure-test.XXXXXX")
    _create_mode=http-error
    local _create_calls_file
    _create_calls_file=$(mktemp "${TMPDIR:-/tmp}/release-smoke-create-calls.XXXXXX")
    printf '0' >"$_create_calls_file"
    ah_curl_wait() {
        local _out=""
        _create_calls_file_value=$(($(<"$_create_calls_file") + 1))
        printf '%s' "$_create_calls_file_value" >"$_create_calls_file"
        while (($#)); do
            if [[ "$1" == -o ]]; then _out=$2; shift 2; else shift; fi
        done
        if [[ "$_create_mode" == lost-accepted || "$_create_mode" == lost-not-accepted ]]; then
            if [[ "$_create_calls_file_value" == 1 ]]; then return 7; fi
            printf '{"spec":{"id":"self-test-id","name":"test"}}' >"$_out"
            printf '201'
        elif [[ "$_create_mode" == http-error ]]; then
            printf '{"error":"created and retrying: hook clone-repo","instanceExists":true,"retrying":true,"instance":{"spec":{"id":"self-test-id","name":"test"},"phase":"Failed","message":"hook clone-repo: pod Pending"},"secret":"sensitive request value"}' >"$_out"
            printf '422'
        else
            printf '{"spec":{"id":"self-test-id","name":"test","capabilities":{"browser":{"web":{"external":false}}}}}' >"$_out"
            printf '201'
        fi
    }
    capture_failure_diagnostics() { _diagnostic_called=$1; printf 'diagnostics captured'; }
    _diagnostic_called=''
    if _create_stdout=$(create_instance '{"name":"test"}'); then
        selftest_fail 'command-substitution create unexpectedly succeeded for HTTP error'
    else
        _create_detail=$(create_failure_detail fallback)
        assert_eq 'create HTTP failure detail and diagnostics survive command substitution' 'create HTTP status=422; diagnostics captured' "$_create_detail"
        [[ "$_create_detail" != *sensitive* ]] && { printf 'PASS create HTTP detail excludes secret fields\n'; count=$((count + 1)); } || selftest_fail 'create HTTP detail should exclude secret fields'
    fi
    _create_mode=subset-mismatch
    if _create_stdout=$(create_instance '{"name":"test","capabilities":{"browser":{"web":{"external":true}}}}'); then
        selftest_fail 'command-substitution create unexpectedly succeeded for subset mismatch'
    else
        _create_detail=$(create_failure_detail fallback)
        assert_eq 'create subset mismatch detail survives command substitution' 'create response did not match requested spec' "$_create_detail"
    fi
    ah_curl_short() { printf '{"phase":"Running","spec":{"id":"self-test-id","name":"test"}}'; }
    _create_mode=lost-accepted
    printf '0' >"$_create_calls_file"
    find_instance_by_name() { [[ "$1" == test ]] && printf '{"spec":{"id":"self-test-id","name":"test"}}' && return 0; return 1; }
    if _create_stdout=$(create_instance '{"name":"test"}'); then
        assert_eq 'accepted create with lost response sends one POST and registers ID' '1:self-test-id' "$(<"$_create_calls_file"):$(jq -r '.ids[-1]' "$STATE_PATH")"
    else
        selftest_fail 'accepted create with lost response should continue successfully'
    fi
    _create_mode=lost-not-accepted
    printf '0' >"$_create_calls_file"
    find_instance_by_name() { return 1; }
    if _create_stdout=$(create_instance '{"name":"test"}'); then
        assert_eq 'unaccepted create with lost response sends one safe retry' 2 "$(<"$_create_calls_file")"
    else
        selftest_fail 'unaccepted create should succeed on its one retry'
    fi
    unset -f ah_curl_short find_instance_by_name
    unset -f ah_curl_wait
    rm -f "$_create_calls_file"
    rm -f "$CREATE_FAILURE_FILE"
    CREATE_FAILURE_FILE=""
    rm -f "$_create_state" "$_create_state-row-create-test.ids"
    STATE_PATH=""
    CURRENT_ROW=""

    # Test previous-tag selection (review point 6).
    # Simulate with canned tag list.
    prev_tag=$(select_prev_tag_from_list "v0.5.4" "v0.5.4
v0.5.3
v0.5.2
v0.5.1-rc.1")
    assert_eq 'prev tag selection below v0.5.4' 'v0.5.3' "$prev_tag"

    prev_tag=$(select_prev_tag_from_list "v0.5.4-rc.1" "v0.5.4
v0.5.3
v0.5.2")
    assert_eq 'prev tag selection below v0.5.4-rc.1' 'v0.5.3' "$prev_tag"

    # Test cleanup tracking when deletion fails, without making cluster calls.
    local _cleanup_state _cleanup_row_file _cleanup_rc
    _cleanup_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-cleanup.XXXXXX")
    printf '{"prefix":"test","ids":[]}\n' >"$_cleanup_state"
    STATE_PATH=$_cleanup_state
    CURRENT_ROW=cleanup-test
    register_id cleanup-fails
    register_id cleanup-succeeds
    _cleanup_row_file="$_cleanup_state-row-cleanup-test.ids"
    RESULTS=()
    FAILURES=0
    pass_row cleanup-test 1s 'instance verified'
    delete_instance_via_api() {
        [[ "$1" == cleanup-succeeds ]]
    }
    cleanup_row_ids cleanup-test && _cleanup_rc=0 || _cleanup_rc=$?
    assert_eq 'cleanup_row_ids reports simulated deletion failure' 1 "$_cleanup_rc"
    assert_eq 'failed deletion remains registered for retry' 'cleanup-fails' "$(jq -r '.ids[]' "$_cleanup_state")"
    [[ -f "$_cleanup_row_file" ]] && {
        assert_eq 'failed deletion remains in row tracking file' cleanup-fails "$(<"$_cleanup_row_file")"
    } || {
        selftest_fail 'failed deletion row tracking file was removed'
    }
    [[ "${RESULTS[0]}" == *'| cleanup-test | FAIL |'* ]] && {
        printf 'PASS cleanup failure changes passing row to FAIL\n'
        count=$((count + 1))
    } || {
        selftest_fail 'cleanup failure did not change passing row to FAIL'
    }
    assert_eq 'cleanup failure increments failure count' 1 "$FAILURES"
    unset -f delete_instance_via_api
    rm -f "$_cleanup_row_file" "$_cleanup_state"

    # Test cleanup tracking when deletion succeeds — IDs are fully removed.
    local _ok_state _ok_row_file
    _ok_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-ok.XXXXXX")
    printf '{"prefix":"ok","ids":[]}\n' >"$_ok_state"
    STATE_PATH=$_ok_state
    CURRENT_ROW=ok-cleanup
    register_id ok-id
    _ok_row_file="$_ok_state-row-ok-cleanup.ids"
    RESULTS=()
    FAILURES=0
    pass_row ok-cleanup 1s 'instance verified'
    delete_instance_via_api() { return 0; }
    cleanup_row_ids ok-cleanup && _ok_rc=0 || _ok_rc=$?
    assert_eq 'cleanup_row_ids reports simulated deletion success' 0 "$_ok_rc"
    assert_eq 'successful deletion unregisters ID' '[]' "$(jq '.ids' "$_ok_state")"
    [[ ! -f "$_ok_row_file" ]] && {
        printf 'PASS successful cleanup removes row tracking file\n'
        count=$((count + 1))
    } || {
        selftest_fail 'successful cleanup left row tracking file'
    }
    [[ "${RESULTS[0]}" == *'| ok-cleanup | PASS |'* ]] && {
        printf 'PASS successful cleanup leaves passing row unchanged\n'
        count=$((count + 1))
    } || {
        selftest_fail 'successful cleanup changed passing row'
    }
    assert_eq 'successful cleanup does not increment failures' 0 "$FAILURES"
    unset -f delete_instance_via_api
    rm -f "$_ok_row_file" "$_ok_state"

    # Test exact key match (review round 2, point 1): LITELLM_API_KEY must NOT
    # match LLM_API_KEY.
    local _keys="LITELLM_API_KEY" _found=false
    IFS=',' read -ra _m_arr <<<"$_keys"
    for _m in "${_m_arr[@]}"; do
        if [[ "$_m" == "LLM_API_KEY" ]]; then
            _found=true
            break
        fi
    done
    if [[ "$_found" == false ]]; then
        printf 'PASS exact key match rejects LITELLM_API_KEY for LLM_API_KEY\n'
        count=$((count + 1))
    else
        selftest_fail 'exact key match: LITELLM_API_KEY should not match LLM_API_KEY'
    fi

    # Test exact key match: LLM_API_KEY DOES match itself.
    _keys="LLM_API_KEY" _found=false
    IFS=',' read -ra _m_arr <<<"$_keys"
    for _m in "${_m_arr[@]}"; do
        if [[ "$_m" == "LLM_API_KEY" ]]; then
            _found=true
            break
        fi
    done
    if [[ "$_found" == true ]]; then
        printf 'PASS exact key match accepts LLM_API_KEY for LLM_API_KEY\n'
        count=$((count + 1))
    else
        selftest_fail 'exact key match: LLM_API_KEY should match LLM_API_KEY'
    fi

    # Test per-row cleanup bookkeeping: register_id writes to row ids file.
    local _test_state _test_row="test-row"
    _test_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-test.XXXXXX")
    printf '{"prefix":"test","ids":[]}\n' >"$_test_state"
    STATE_PATH="$_test_state"
    CURRENT_ROW="$_test_row"
    register_id "test-id-1"
    register_id "test-id-2"
    CURRENT_ROW=""
    local _row_ids_file="$_test_state-row-$_test_row.ids"
    if [[ -f "$_row_ids_file" ]]; then
        local _line_count
        _line_count=$(wc -l <"$_row_ids_file")
        if [[ "$_line_count" -eq 2 ]]; then
            printf 'PASS per-row cleanup bookkeeping (2 IDs in row file)\n'
            count=$((count + 1))
        else
            selftest_fail "per-row cleanup bookkeeping: expected 2 IDs, got $_line_count"
        fi
    else
        selftest_fail 'per-row cleanup bookkeeping: row ids file missing'
    fi
    rm -f "$_row_ids_file" "$_test_state"

    # Test (a): classify_state_ids splits IDs using the healthy function.
    local _classify_state
    _classify_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-classify.XXXXXX")
    printf '{"prefix":"cls","ids":["id-a","id-b","id-c"],"recoverIds":[]}\n' >"$_classify_state"
    # Fake healthy: id-a and id-c came up, id-b did not.
    _fake_has_release() {
        [[ "$1" == "id-a" || "$1" == "id-c" ]]
    }
    classify_state_ids "$_classify_state" _fake_has_release
    local _release_ids _recover_ids
    _release_ids=$(jq -r '.ids[]?' "$_classify_state" 2>/dev/null | sort)
    _recover_ids=$(jq -r '.recoverIds[]?' "$_classify_state" 2>/dev/null | sort)
    assert_eq 'classify_state_ids: ids (healthy)' $'id-a\nid-c' "$_release_ids"
    assert_eq 'classify_state_ids: recoverIds (not healthy)' 'id-b' "$_recover_ids"
    rm -f "$_classify_state"

    # Test (b): wait_records_gone — fake lister prints IDs twice then nothing.
    local _wait_file
    _wait_file=$(mktemp "${TMPDIR:-/tmp}/release-smoke-wait.XXXXXX")
    printf '2\n' >"$_wait_file"
    _fake_lister_gone() {
        local _n
        _n=$(<$_wait_file)
        if ((_n <= 0)); then
            return 0
        fi
        printf '%s\n' $((_n - 1)) >"$_wait_file"
        printf 'leftover\n'
    }
    if wait_records_gone _fake_lister_gone 10 1; then
        printf 'PASS wait_records_gone empties\n'
        count=$((count + 1))
    else
        selftest_fail 'wait_records_gone should succeed when lister empties'
    fi
    rm -f "$_wait_file"

    # Test (b2): wait_records_gone — fake lister never empties, times out.
    _fake_lister_never() {
        printf 'still-there\n'
    }
    local _wrg_output
    _wrg_output=$(wait_records_gone _fake_lister_never 2 1 2>&1) && {
        selftest_fail 'wait_records_gone should time out on never-empty lister'
    } || {
        printf 'PASS wait_records_gone times out\n'
        count=$((count + 1))
    }

    # Test (c): parse state file without recoverIds (old format → no recover rows).
    local _old_state
    _old_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-old.XXXXXX")
    printf '{"prefix":"old","ids":["id-x"]}\n' >"$_old_state"
    local _old_recover
    _old_recover=$(jq -r '.recoverIds[]?' "$_old_state" 2>/dev/null || true)
    assert_eq 'old state file has no recoverIds' '' "$_old_recover"
    rm -f "$_old_state"

    # Deliberately fail an assertion, prove it returns nonzero and increments
    # the failure count, then clear only this expected failure.
    local _neg_before=$_st_fails _neg_rc=0
    assert_eq 'deliberate negative self-test' 'expected-value' 'actual-value' || _neg_rc=$?
    if [[ $_neg_rc -ne 0 && $_st_fails -eq $((_neg_before + 1)) ]]; then
        printf 'PASS negative self-test proves failed assertions return nonzero\n'
        count=$((count + 1))
        _st_fails=$_neg_before
    else
        selftest_fail 'negative self-test: failed assertion did not return nonzero and increment failure count'
    fi

    # Test run_delete_row creates a delete-check instance when state is empty.
    local _del_state _del_row
    _del_state=$(mktemp "${TMPDIR:-/tmp}/release-smoke-delrow.XXXXXX")
    printf '{"prefix":"delrow","ids":[]}\n' >"$_del_state"
    STATE_PATH="$_del_state"
    PREFIX=delrow
    RESULTS=()
    FAILURES=0
    # Stub: create_instance always succeeds, returns a spec with an ID.
    create_instance() {
        printf '{"spec":{"id":"delrow-check","name":"delrow-delete-check"}}'
        return 0
    }
    # Stub: ah_curl_short for validation.
    ah_curl_short() {
        printf '[{"spec":{"id":"delrow-check","name":"delrow-delete-check"}}]'
    }
    # Stub: ah_curl_wait for delete.
    ah_curl_wait() { printf '204'; }
    # Stub: kubectl get namespace (namespace gone).
    kubectl() { [[ "$1" == "get" ]] && return 1; return 0; }
    # Stub: wait_records_gone (records gone).
    wait_records_gone() { return 0; }
    _del_row=delete
    run_delete_row
    [[ "${RESULTS[0]}" == *'| delete | PASS |'* ]] && {
        printf 'PASS delete row creates and deletes check instance when state is empty\n'
        count=$((count + 1))
    } || {
        selftest_fail 'delete row should pass when state is empty'
    }
    # Verify the ID was unregistered on success.
    assert_eq 'delete row unregisters ID on success' '[]' "$(jq '.ids' "$_del_state")"
    unset -f create_instance ah_curl_short ah_curl_wait kubectl wait_records_gone
    rm -f "$_del_state" "$_del_state-row-delete.ids"

    # Test run_delete_row error path: creation failure fails the row.
    RESULTS=()
    FAILURES=0
    create_instance() { return 1; }
    run_delete_row
    [[ "${RESULTS[0]}" == *'| delete | FAIL |'* ]] && {
        printf 'PASS delete row fails when check instance creation fails\n'
        count=$((count + 1))
    } || {
        selftest_fail 'delete row should fail when check instance creation fails'
    }
    unset -f create_instance

    # ---- check_pod_stable_health self-tests ----
    # Override kubectl to return canned pod JSON for health checks.
    local _canned_pod_json=""
    kubectl_health() {
        if [[ "$1" == "get" && "$2" == "pods" ]]; then
            printf '%s' "$_canned_pod_json"
            return 0
        fi
        return 1
    }

    # Test 1: healthy pod (all containers ready, init containers completed)
    _canned_pod_json='{"items":[{"metadata":{"name":"agent-0"},"spec":{"containers":[{"name":"agent"},{"name":"toolbox"}]},"status":{"initContainerStatuses":[{"name":"init","ready":true,"restartCount":0,"state":{"terminated":{"reason":"Completed"}}}],"containerStatuses":[{"name":"agent","ready":true,"restartCount":0},{"name":"toolbox","ready":true,"restartCount":0}]}}]}'
    if check_pod_stable_health _test_health kubectl_health >/dev/null 2>&1; then
        printf 'PASS check_pod_stable_health: healthy pod passes\n'
        count=$((count + 1))
    else
        selftest_fail 'check_pod_stable_health: healthy pod should pass'
    fi

    # Test 2: sidecar restarted once (restartCount > 0)
    _canned_pod_json='{"items":[{"metadata":{"name":"agent-0"},"spec":{"containers":[{"name":"agent"},{"name":"code-server"}]},"status":{"containerStatuses":[{"name":"agent","ready":true,"restartCount":0},{"name":"code-server","ready":true,"restartCount":1}]}}]}'
    local _health_detail
    if _health_detail=$(check_pod_stable_health _test_health kubectl_health 2>/dev/null); then
        selftest_fail 'check_pod_stable_health: restarted sidecar should fail'
    else
        [[ "$_health_detail" == *code-server* ]] && {
            printf 'PASS check_pod_stable_health: restarted sidecar detected\n'
            count=$((count + 1))
        } || {
            selftest_fail 'check_pod_stable_health: restart detail should name container'
        }
    fi

    # Test 3: CrashLoopBackOff
    _canned_pod_json='{"items":[{"metadata":{"name":"agent-0"},"spec":{"containers":[{"name":"agent"},{"name":"web-share"}]},"status":{"containerStatuses":[{"name":"agent","ready":true,"restartCount":0},{"name":"web-share","ready":false,"restartCount":3,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}}]}'
    if _health_detail=$(check_pod_stable_health _test_health kubectl_health 2>/dev/null); then
        selftest_fail 'check_pod_stable_health: CrashLoopBackOff should fail'
    else
        [[ "$_health_detail" == *CrashLoopBackOff* ]] && {
            printf 'PASS check_pod_stable_health: CrashLoopBackOff detected\n'
            count=$((count + 1))
        } || {
            selftest_fail 'check_pod_stable_health: CrashLoopBackOff detail should name reason'
        }
    fi

    # Test 4: init container failed (terminated reason != Completed)
    _canned_pod_json='{"items":[{"metadata":{"name":"agent-0"},"spec":{"containers":[{"name":"agent"}]},"status":{"initContainerStatuses":[{"name":"clone","ready":false,"restartCount":0,"state":{"terminated":{"reason":"Error","exitCode":1}}}],"containerStatuses":[{"name":"agent","ready":true,"restartCount":0}]}}]}'
    if _health_detail=$(check_pod_stable_health _test_health kubectl_health 2>/dev/null); then
        selftest_fail 'check_pod_stable_health: failed init container should fail'
    else
        [[ "$_health_detail" == *clone* ]] && {
            printf 'PASS check_pod_stable_health: failed init container detected\n'
            count=$((count + 1))
        } || {
            selftest_fail 'check_pod_stable_health: init failure detail should name container'
        }
    fi
    unset -f kubectl_health

    # ---- Coverage guard: every seed must have a row ----
    # Reads seed names from internal/capabilityseeds/seeds/ and checks each
    # capability has either: its own row in run_row's case statement, or is
    # covered by the all-caps rows.
    local seed_dir="$(dirname "$0")/../internal/capabilityseeds/seeds"
    if [[ -d "$seed_dir" ]]; then
        local _seed_name _covered _seed_cap _row_cap
        for _seed_name in "$seed_dir"/*.yaml; do
            [[ -f "$_seed_name" ]] || continue
            local _base
            _base=${_seed_name##*/}
            _seed_cap=$(sed -n '/^metadata:/,/^[^ ]/p' "$seed_dir/$_base" | grep 'name:' | head -1 | sed 's/.*name: //' | tr -d '[:space:]') || true
            [[ -n "$_seed_cap" ]] || continue
            # Row names may use the capability name with hyphens removed (code-server →
            # codeserver), or the name as-is (web-share).  k8s-sandbox → create-sandbox
            # (row name drops the k8s- prefix).  k8s-awareness has no dedicated row; it
            # is covered by the all-caps rows.
            _row_cap=${_seed_cap//-/}
            _covered=false
            # Check for a dedicated row: create-<cap>, create-<cap-without-hyphens>, or
            # the cap name in run_capability_row's case (e.g. "k8s-sandbox)").
            local _grep_output
            _grep_output=$(grep -F "$_seed_cap" "$0" 2>/dev/null || true)
            if [[ -n "$_grep_output" ]]; then
                # Check if any line contains the cap name followed by ) (case statement)
                # or contains run_capability or create-
                if printf '%s\n' "$_grep_output" | grep -qE '\)|run_capability|create-'; then
                    _covered=true
                fi
            fi
            # Also check for create-<row_cap> (e.g. create-codeserver)
            if grep -Fq "create-$_row_cap" "$0" 2>/dev/null; then
                _covered=true
            fi
            # k8s-awareness is covered by all-caps rows (no dedicated row)
            if [[ "$_seed_cap" == "k8s-awareness" ]]; then
                _covered=true
            fi
            if $_covered; then
                printf 'PASS coverage guard: seed %s has a row\n' "$_seed_cap"
                count=$((count + 1))
            else
                selftest_fail "coverage guard: seed $_seed_cap has no corresponding row"
            fi
        done
    fi

    # check_task_skill_mounts: passes when every skill ConfigMap is mounted
    # under a skills directory, fails and names the unmounted one otherwise.
    _tsm_cms='{"items":[{"metadata":{"name":"hive-t1-skill-uploads"}},{"metadata":{"name":"hive-t1-skill-smoke-custom"}},{"metadata":{"name":"other"}}]}'
    _tsm_pod_ok='{"spec":{"volumes":[{"name":"skill-uploads","configMap":{"name":"hive-t1-skill-uploads"}},{"name":"skill-smoke-custom","configMap":{"name":"hive-t1-skill-smoke-custom"}}],"containers":[{"name":"task","volumeMounts":[{"name":"skill-uploads","mountPath":"/home/opencode/.config/opencode/skills/uploads"},{"name":"skill-smoke-custom","mountPath":"/home/opencode/.config/opencode/skills/smoke-custom"}]}]}}'
    _tsm_pod_bad='{"spec":{"volumes":[{"name":"skill-uploads","configMap":{"name":"hive-t1-skill-uploads"}}],"containers":[{"name":"task","volumeMounts":[{"name":"skill-uploads","mountPath":"/home/opencode/.config/opencode/skills/uploads"}]}]}}'
    _tsm_pod=$_tsm_pod_ok
    kubectl() { case "$2" in cm) printf '%s' "$_tsm_cms" ;; pod) printf '%s' "$_tsm_pod" ;; *) return 1 ;; esac; }
    check_task_skill_mounts t1 task-pod >/dev/null && _tsm=pass || _tsm=fail
    assert_eq 'task skill mount check passes when every skill ConfigMap is mounted' pass "$_tsm"
    _tsm_pod=$_tsm_pod_bad
    _tsm=$(check_task_skill_mounts t1 task-pod) && _tsm_rc=0 || _tsm_rc=1
    assert_eq 'task skill mount check fails and names the unmounted ConfigMap' '1:skill ConfigMaps not mounted in the task pod: hive-t1-skill-smoke-custom' "$_tsm_rc:$_tsm"

    # check_spec_subset compares opencodeConfigJson parsed, since AgentHive
    # stores it re-serialized as the agent's seed file (#812).
    _css_req='{"name":"t","agentType":"opencode","opencodeConfigJson":"{\"provider\":{\"llm\":{\"models\":{\"m\":{}}}}}"}'
    _css_resp='{"spec":{"agentType":"opencode","opencodeConfigJson":"{\n  \"provider\": {\n    \"llm\": {\n      \"models\": {\n        \"m\": {}\n      }\n    }\n  }\n}"}}'
    check_spec_subset "$_css_req" "$_css_resp" && _css=pass || _css=fail
    assert_eq 'spec check accepts a re-serialized opencodeConfigJson seed' pass "$_css"
    _css_resp='{"spec":{"agentType":"opencode","opencodeConfigJson":"{\"provider\":{\"other\":{}}}"}}'
    check_spec_subset "$_css_req" "$_css_resp" && _css=pass || _css=fail
    assert_eq 'spec check rejects an opencodeConfigJson seed with different content' fail "$_css"

    # wait_buildkit_ready: re-fetches only while BuildKit is in its transient
    # "not ready yet" state, and leaves any other phase to the caller.
    sleep() { :; }
    _wbr_calls=0
    ah_curl_short() { _wbr_calls=$((_wbr_calls + 1)); printf '{"phase":"Running"}'; }
    _wbr=$(wait_buildkit_ready b1 '{"phase":"Degraded","message":"buildkitd: running, not ready yet"}')
    assert_eq 'BuildKit wait re-fetches a transient Degraded agent until Running' Running "$(jq -r .phase <<<"$_wbr")"
    _wbr=$(wait_buildkit_ready b1 '{"phase":"Updating","message":"starting: buildkitd 0/1 ready"}')
    assert_eq 'BuildKit wait re-fetches an agent whose buildkitd is starting' Running "$(jq -r .phase <<<"$_wbr")"
    _wbr=$(wait_buildkit_ready b1 '{"phase":"Updating","message":"applying the latest change"}')
    assert_eq 'BuildKit wait leaves an unrelated Updating agent to the caller' Updating "$(jq -r .phase <<<"$_wbr")"
    _wbr=$(wait_buildkit_ready b1 '{"phase":"Degraded","message":"agent: CrashLoopBackOff"}')
    assert_eq 'BuildKit wait leaves another Degraded agent to the caller' Degraded "$(jq -r .phase <<<"$_wbr")"
    ah_curl_short() { return 1; }
    wait_buildkit_ready b1 '{"phase":"Degraded","message":"buildkitd: running, not ready yet"}' >/dev/null && _wbr=ok || _wbr=fail
    assert_eq 'BuildKit wait fails when the agent cannot be fetched' fail "$_wbr"
    unset -f sleep

    # ---- exec_check_file self-tests ----
    # Simulate exec via kubectl override. The real exec_check_file captures
    # stdout+stderr (2>&1) and matches on the marker string.
    # Case 1: file present (container prints AH_FILE_PRESENT)
    kubectl() { printf 'AH_FILE_PRESENT'; return 0; }
    assert_eq 'exec_check_file: file present' present "$(exec_check_file ns pod agent /path/to/token)"

    # Case 2: file absent (container prints AH_FILE_ABSENT)
    kubectl() { printf 'AH_FILE_ABSENT'; return 0; }
    assert_eq 'exec_check_file: file absent' absent "$(exec_check_file ns pod browser /path/to/token)"

    # Case 3: exec error — realistic: rc=1 with "container not valid" on stderr
    kubectl() { printf 'error: container "browser" is not valid for pod "test-pod"' >&2; return 1; }
    local _ecf_result
    _ecf_result=$(exec_check_file ns pod browser /path/to/token)
    [[ "$_ecf_result" == error:* ]] && {
        printf 'PASS exec_check_file: exec error detected (container not valid)\n'
        count=$((count + 1))
    } || {
        selftest_fail "exec_check_file: exec error not detected, got: $_ecf_result"
    }

    # Case 4: exec error (non-marker output with exit 126 — permission denied)
    kubectl() { printf 'permission denied' >&2; return 126; }
    _ecf_result=$(exec_check_file ns pod agent /path/to/token)
    [[ "$_ecf_result" == error:* ]] && {
        printf 'PASS exec_check_file: exec error detected (non-zero exit)\n'
        count=$((count + 1))
    } || {
        selftest_fail "exec_check_file: exec error not detected for exit 126, got: $_ecf_result"
    }

    # ---- sandbox row self-tests (full run_capability_row with fake kubectl) ----
    # These test the sandbox row's flow: good case, browser-missing→FAIL,
    # token-in-browser→FAIL, exec-error-in-agent→FAIL.
    # Note: exec_check_file runs kubectl inside $() so kubectl overrides cannot
    # use global counter vars — match on container name via arguments instead.
    RESULTS=()
    FAILURES=0
    CURRENT_ROW=create-sandbox
    PREFIX=st-sandbox
    STATE_PATH=$(mktemp "${TMPDIR:-/tmp}/release-smoke-sandbox.XXXXXX")
    printf '{"prefix":"st-sandbox","ids":[]}\n' >"$STATE_PATH"
    CREATE_FAILURE_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-sandbox-fail.XXXXXX")

    _sandbox_kubectl() {
        if [[ "$1" == "get" && "$2" == "namespace" ]]; then return 0; fi
        if [[ "$1" == "get" && "$2" == "pods" ]]; then printf 'sandbox-agent-0'; return 0; fi
        if [[ "$1" == "exec" ]]; then
            # Find -c <container> arg (stop at -- which separates kubectl flags from command).
            local c=""
            shift; while (($#)); do
                [[ "$1" == "--" ]] && break
                if [[ "$1" == "-c" ]]; then c="$2"; shift 2; else shift; fi
            done
            case "$c" in
                agent) printf 'AH_FILE_PRESENT' ;; # present
                browser) printf 'AH_FILE_ABSENT' ;; # absent
            esac
            return 0
        fi
        return 0
    }
    kubectl() { _sandbox_kubectl "$@"; }
    create_instance() { printf '{"spec":{"id":"st-sb-1","name":"test"}}'; return 0; }
    check_health() { return 0; }
    cleanup_row_ids() { return 0; }
    run_capability_row create-sandbox k8s-sandbox
    [[ "${RESULTS[0]}" == *'| create-sandbox | PASS |'* ]] && {
        printf 'PASS sandbox row: good case (agent token present, browser absent)\n'
        count=$((count + 1))
    } || {
        selftest_fail "sandbox row good case: ${RESULTS[0]}"
    }

    # Negative: browser container missing → exec error → FAIL
    RESULTS=(); FAILURES=0
    _sandbox_kubectl() {
        if [[ "$1" == "get" && "$2" == "namespace" ]]; then return 0; fi
        if [[ "$1" == "get" && "$2" == "pods" ]]; then printf 'sandbox-agent-0'; return 0; fi
        if [[ "$1" == "exec" ]]; then
            local c=""
            shift; while (($#)); do
                [[ "$1" == "--" ]] && break
                if [[ "$1" == "-c" ]]; then c="$2"; shift 2; else shift; fi
            done
            case "$c" in
                agent) printf 'AH_FILE_PRESENT'; return 0 ;;
                browser) printf 'error: container "browser" is not valid: container browser not found' >&2; return 1 ;;
            esac
        fi
        return 0
    }
    kubectl() { _sandbox_kubectl "$@"; }
    run_capability_row create-sandbox k8s-sandbox
    [[ "${RESULTS[0]}" == *'| create-sandbox | FAIL |'* ]] && {
        printf 'PASS sandbox row: browser container missing → FAIL\n'
        count=$((count + 1))
    } || {
        selftest_fail "sandbox row browser missing: ${RESULTS[0]}"
    }

    # Negative: token present in browser → FAIL
    RESULTS=(); FAILURES=0
    _sandbox_kubectl() {
        if [[ "$1" == "get" && "$2" == "namespace" ]]; then return 0; fi
        if [[ "$1" == "get" && "$2" == "pods" ]]; then printf 'sandbox-agent-0'; return 0; fi
        if [[ "$1" == "exec" ]]; then
            local c=""
            shift; while (($#)); do
                [[ "$1" == "--" ]] && break
                if [[ "$1" == "-c" ]]; then c="$2"; shift 2; else shift; fi
            done
            case "$c" in
                agent) printf 'AH_FILE_PRESENT' ;;
                browser) printf 'AH_FILE_PRESENT' ;; # present (should be absent)
            esac
            return 0
        fi
        return 0
    }
    kubectl() { _sandbox_kubectl "$@"; }
    run_capability_row create-sandbox k8s-sandbox
    [[ "${RESULTS[0]}" == *'| create-sandbox | FAIL |'* ]] && {
        printf 'PASS sandbox row: token in browser → FAIL\n'
        count=$((count + 1))
    } || {
        selftest_fail "sandbox row token in browser: ${RESULTS[0]}"
    }

    # Negative: exec error in agent container → FAIL (not "no token")
    RESULTS=(); FAILURES=0
    _sandbox_kubectl() {
        if [[ "$1" == "get" && "$2" == "namespace" ]]; then return 0; fi
        if [[ "$1" == "get" && "$2" == "pods" ]]; then printf 'sandbox-agent-0'; return 0; fi
        if [[ "$1" == "exec" ]]; then
            printf 'error: pod sandbox-agent-0 is not running' >&2; return 1
        fi
        return 0
    }
    kubectl() { _sandbox_kubectl "$@"; }
    run_capability_row create-sandbox k8s-sandbox
    [[ "${RESULTS[0]}" == *'| create-sandbox | FAIL |'* ]] && {
        printf 'PASS sandbox row: exec error in agent → FAIL\n'
        count=$((count + 1))
    } || {
        selftest_fail "sandbox row exec error agent: ${RESULTS[0]}"
    }
    [[ "${RESULTS[0]}" == *'exec error'* ]] && {
        printf 'PASS sandbox row: exec error message in detail\n'
        count=$((count + 1))
    } || {
        selftest_fail "sandbox row exec error detail missing: ${RESULTS[0]}"
    }

    unset -f kubectl create_instance check_health cleanup_row_ids
    rm -f "$STATE_PATH" "$STATE_PATH-row-create-sandbox.ids" "$CREATE_FAILURE_FILE"
    CREATE_FAILURE_FILE=""
    STATE_PATH=""
    CURRENT_ROW=""

    # ---- Row name validation self-tests ----

    # Test: valid row name passes
    ROWS=create-buildkit
    RESULTS=()
    validate_rows && owned=yes || owned=no
    assert_eq 'validate_rows: single valid row' yes "$owned"

    # Test: valid list passes
    ROWS=create-buildkit,create-sandbox,delete
    validate_rows && owned=yes || owned=no
    assert_eq 'validate_rows: valid list' yes "$owned"

    # Test: all passes
    ROWS=all
    validate_rows && owned=yes || owned=no
    assert_eq 'validate_rows: all is valid' yes "$owned"

    # Test: empty string rejected
    ROWS=""
    local _vr_err
    _vr_err=$(mktemp)
    if validate_rows 2>"$_vr_err"; then
        selftest_fail 'validate_rows should reject empty string'
    else
        printf 'PASS validate_rows rejects empty string\n'
        count=$((count + 1))
    fi
    rm -f "$_vr_err"

    # ---- controller restart summary self-tests ----
    local _pod_start _pod_end _summary_ok
    _pod_start='{"items":[{"metadata":{"name":"agenthive-a","uid":"uid-a"},"status":{"containerStatuses":[{"name":"agenthive","restartCount":0}]}}]}'
    _pod_end='{"items":[{"metadata":{"name":"agenthive-a","uid":"uid-a"},"status":{"containerStatuses":[{"name":"agenthive","restartCount":0}]}}]}'
    CONTROLLER_START_SNAPSHOT=$(controller_snapshot_from_json "$_pod_start")
    CONTROLLER_END_SNAPSHOT=$(controller_snapshot_from_json "$_pod_end")
    RESULTS=(); FAILURES=0
    append_controller_restarts_summary
    assert_eq 'controller restart summary passes unchanged pod' '| controller-restarts | PASS | - | 0 restarts |' "${RESULTS[0]}"
    _pod_end='{"items":[{"metadata":{"name":"agenthive-old","uid":"uid-old","creationTimestamp":"2026-12-26T01:00:00Z","deletionTimestamp":"2026-12-26T02:00:00Z"},"status":{"containerStatuses":[{"name":"agenthive","restartCount":0}]}},{"metadata":{"name":"agenthive-new","uid":"uid-new","creationTimestamp":"2026-12-26T02:00:00Z"},"status":{"containerStatuses":[{"name":"agenthive","restartCount":0}]}}]}'
    _summary_ok=$(controller_snapshot_from_json "$_pod_end" | jq -r '.name + ":" + .uid')
    assert_eq 'controller snapshot ignores terminating pod and selects newest' 'agenthive-new:uid-new' "$_summary_ok"
    _pod_end='{"items":[{"metadata":{"name":"agenthive-a","uid":"uid-a"},"status":{"containerStatuses":[{"name":"agenthive","restartCount":1,"lastState":{"terminated":{"reason":"OOMKilled","exitCode":137}}}]}}]}'
    CONTROLLER_END_SNAPSHOT=$(controller_snapshot_from_json "$_pod_end")
    RESULTS=(); FAILURES=0
    append_controller_restarts_summary
    assert_eq 'controller restart summary reports OOMKilled and exit code' '| controller-restarts | FAIL | - | 1 restart(s); last termination OOMKilled (exit code 137) |' "${RESULTS[0]}"
    _pod_end='{"items":[{"metadata":{"name":"agenthive-b","uid":"uid-b"},"status":{"containerStatuses":[{"name":"agenthive","restartCount":0}]}}]}'
    CONTROLLER_END_SNAPSHOT=$(controller_snapshot_from_json "$_pod_end")
    RESULTS=(); FAILURES=0
    append_controller_restarts_summary
    _summary_ok=false
    [[ "${RESULTS[0]}" == *'pod replaced'* ]] && _summary_ok=true
    assert_eq 'controller restart summary reports replaced pod' true "$_summary_ok"
    CONTROLLER_END_SNAPSHOT=""
    RESULTS=(); FAILURES=0
    append_controller_restarts_summary
    _summary_ok=false
    [[ "${RESULTS[0]}" == *'could not read AgentHive pod'* ]] && _summary_ok=true
    assert_eq 'controller restart summary fails unreadable pod' true "$_summary_ok"

    # Test: trailing comma (empty field) rejected with otherwise valid names
    ROWS=create-buildkit,
    _vr_err=$(mktemp)
    if validate_rows 2>"$_vr_err"; then
        selftest_fail 'validate_rows should reject trailing comma'
    else
        grep -q 'comma' "$_vr_err" && {
            printf 'PASS validate_rows rejects trailing comma\n'
            count=$((count + 1))
        } || selftest_fail 'validate_rows trailing comma message missing'
    fi
    rm -f "$_vr_err"

    # Test: unknown row name fails
    ROWS=unknown-row
    _vr_err=$(mktemp)
    if validate_rows 2>"$_vr_err"; then
        selftest_fail 'validate_rows should reject unknown row name'
    else
        printf 'PASS validate_rows rejects unknown row name\n'
        count=$((count + 1))
    fi
    rm -f "$_vr_err"

    # Test: several unknown names reported at once
    ROWS=foo,bar
    _vr_err=$(mktemp)
    if validate_rows 2>"$_vr_err"; then
        selftest_fail 'validate_rows should reject multiple unknown row names'
    else
        grep -q 'foo' "$_vr_err" && grep -q 'bar' "$_vr_err" && {
            printf 'PASS validate_rows reports all unknown names at once\n'
            count=$((count + 1))
        } || selftest_fail 'validate_rows should list both unknown names'
    fi
    rm -f "$_vr_err"

    # Test: summary row name rejected
    ROWS=controller-panics
    _vr_err=$(mktemp)
    if validate_rows 2>"$_vr_err"; then
        selftest_fail 'validate_rows should reject summary row name'
    else
        grep -q 'summary' "$_vr_err" && {
            printf 'PASS validate_rows rejects summary row with message\n'
            count=$((count + 1))
        } || selftest_fail 'validate_rows summary row message missing'
    fi
    rm -f "$_vr_err"

    # Test: second summary row name rejected
    ROWS=controller-rbac
    _vr_err=$(mktemp)
    if validate_rows 2>"$_vr_err"; then
        selftest_fail 'validate_rows should reject controller-rbac'
    else
        printf 'PASS validate_rows rejects controller-rbac\n'
        count=$((count + 1))
    fi
    rm -f "$_vr_err"
    ROWS=controller-restarts
    _vr_err=$(mktemp)
    if validate_rows 2>"$_vr_err"; then
        selftest_fail 'validate_rows should reject controller-restarts'
    else
        printf 'PASS validate_rows rejects controller-restarts\n'
        count=$((count + 1))
    fi
    rm -f "$_vr_err"

    # Test: empty name in list rejected (with otherwise valid names)
    ROWS=create-buildkit,,delete
    _vr_err=$(mktemp)
    if validate_rows 2>"$_vr_err"; then
        selftest_fail 'validate_rows should reject empty name'
    else
        grep -q 'empty name' "$_vr_err" && {
            printf 'PASS validate_rows rejects empty name in list\n'
            count=$((count + 1))
        } || selftest_fail 'validate_rows empty name message missing'
    fi
    rm -f "$_vr_err"

    # Test: mixed valid + summary + unknown
    ROWS=create-buildkit,controller-panics,unknown-row
    _vr_err=$(mktemp)
    if validate_rows 2>"$_vr_err"; then
        selftest_fail 'validate_rows should reject mixed valid+summary+unknown'
    else
        grep -q 'summary' "$_vr_err" && grep -q 'unknown' "$_vr_err" && {
            printf 'PASS validate_rows reports both summary and unknown errors\n'
            count=$((count + 1))
        } || selftest_fail 'validate_rows mixed errors incomplete'
    fi
    rm -f "$_vr_err"

    # Test: VALID_ROWS matches run_row dispatch (coverage guard).
    # Extract case labels from run_row's case statement.
    local _dispatch_rows _valid_sorted
    _dispatch_rows=$(sed -n '/^run_row/,/^\s*\*.*die.*unknown row/p' "$0" \
        | sed -n '/case.*row_name.*in/,/\*)/p' \
        | tr '|' '\n' \
        | sed 's/^[[:space:]]*//;s/).*//' \
        | grep -v '^case' \
        | grep -E '^[a-z]' \
        | sort -u)
    _valid_sorted=$(printf '%s\n' "${VALID_ROWS[@]}" | sort -u)
    if [[ "$_dispatch_rows" == "$_valid_sorted" ]]; then
        printf 'PASS VALID_ROWS matches run_row dispatch\n'
        count=$((count + 1))
    else
        selftest_fail 'VALID_ROWS does not match run_row dispatch'
    fi

    # ---- cleanup() table-printing self-tests ----
    # These run in a subshell with cleanup helpers stubbed so they make no
    # real calls. TABLE_PRINTED and cleanup are the only state that matters.
    # cleanup captures $? as its first action, so we trigger a non-zero status
    # by running a failing command immediately before calling it.

    # Test: cleanup prints table on error when TABLE_PRINTED is false
    RESULTS=()
    pass_row test-row 1s 'detail'
    TABLE_PRINTED=false
    local _cleanup_out
    _cleanup_out=$(
        cleanup_ids() { :; }
        cleanup_creds() { :; }
        stop_port_forward() { :; }
        CUSTOM_SKILL_BACKUP_FILE=""
        CREATE_FAILURE_FILE=""
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        NETWORK_POLICY_BACKUP_FILE=""
        CUSTOM_SKILL_EXISTED=unknown
        STATE_PATH=""
        AH=""
        false; cleanup 2>&1
    ) || true
    [[ "$_cleanup_out" == *'| test-row | PASS |'* ]] && {
        printf 'PASS cleanup prints table on error\n'
        count=$((count + 1))
    } || {
        selftest_fail 'cleanup should print table on error when TABLE_PRINTED is false'
    }
    RESULTS=()

    # Test: cleanup does NOT print table when TABLE_PRINTED is true
    RESULTS=()
    pass_row test-row 1s 'detail'
    TABLE_PRINTED=true
    _cleanup_out=$(
        cleanup_ids() { :; }
        cleanup_creds() { :; }
        stop_port_forward() { :; }
        CUSTOM_SKILL_BACKUP_FILE=""
        CREATE_FAILURE_FILE=""
        SETTINGS_BACKUP_FILE=""
        SETTINGS_REMOVED_KEYS_FILE=""
        NETWORK_POLICY_BACKUP_FILE=""
        CUSTOM_SKILL_EXISTED=unknown
        STATE_PATH=""
        AH=""
        false; cleanup 2>&1
    ) || true
    [[ "$_cleanup_out" != *'| row |'* ]] && {
        printf 'PASS cleanup omits table when already printed\n'
        count=$((count + 1))
    } || {
        selftest_fail 'cleanup should not print table when TABLE_PRINTED is true'
    }
    RESULTS=()
    TABLE_PRINTED=false

    # Test: die inside $(...) does not add table to captured output
    RESULTS=()
    pass_row test-row 1s 'detail'
    TABLE_PRINTED=false
    local _subshell_out
    _subshell_out=$(die 'test error' 2>&1) || true
    # die just prints the error; cleanup (only in main shell's EXIT trap)
    # would print the table. The subshell's die output must not contain it.
    [[ "$_subshell_out" != *'| test-row | PASS |'* ]] && {
        printf 'PASS die in subshell does not print table\n'
        count=$((count + 1))
    } || {
        selftest_fail 'die in subshell must not print results table'
    }
    RESULTS=()
    TABLE_PRINTED=false

    # ---- restricted-sandbox-guard: one good run, and one bad run per check ----
    _guard_case() {
        # $1: fault to inject; $2: text the result row must contain
        local fault=$1 want=$2 got
        got=$(
            RESULTS=(); FAILURES=0; PREFIX=st; AH=http://unused; GUARD_LABEL_TRIES=1; NETWORK_POLICY_BACKUP_FILE=""
            _restored=$(mktemp "${TMPDIR:-/tmp}/release-smoke-guard.XXXXXX")
            sleep() { :; }
            ah_curl_short() { printf '{"mode":"open","ingressFrom":["a"],"agentEgress":"open","effectiveMode":"open"}'; }
            ah_curl_wait() {
                local body; body=$(if [[ "${*: -1}" == '@-' ]]; then cat; else cat "${*: -1:1}" 2>/dev/null || cat "${NETWORK_POLICY_BACKUP_FILE}"; fi)
                local egress; egress=$(jq -r .agentEgress <<<"$body")
                [[ "$fault" == set && "$egress" == restricted ]] && { printf 500; return; }
                [[ "$fault" == restore && "$egress" == open ]] && { printf 500; return; }
                printf '%s' "$egress" >"$_restored"; printf 200
            }
            create_instance() { [[ "$fault" != create ]] && printf '{"spec":{"id":"g1"}}'; }
            create_failure_detail() { printf 'boom'; }
            check_health() { [[ "$fault" != health ]]; }
            cleanup_row_ids() { return 0; }
            kubectl() {
                local stdin=""
                case "$1 $2" in
                    'get namespace')
                        if [[ "$(cat "$_restored")" == restricted ]]; then
                            [[ "$fault" == nolabel ]] || printf true
                        elif [[ "$fault" == staylabel ]]; then printf true; fi
                        return 0 ;;
                    'get pods') printf 'g1-0'; return 0 ;;
                esac
                [[ "$1" == exec ]] || return 1
                [[ "$fault" == exec ]] && { printf 'error: unable to upgrade connection' >&2; return 1; }
                # Like the real one: stdin reaches the container only with -i.
                [[ "$*" == *' create -f -' && "$2" == -i ]] && stdin=$(cat)
                case "$*" in
                    *' create -f -')
                        [[ -n "$stdin" ]] || { printf 'error: no objects passed to create' >&2; return 1; }
                        if [[ "$stdin" == *'"Egress"'* && "$fault" != egress ]]; then
                            printf 'denied request: AgentHive manages outbound traffic for this sandbox.' >&2; return 1
                        fi
                        [[ "$stdin" == *'"Ingress"'* && "$fault" == ingress ]] && { printf 'denied' >&2; return 1; }
                        return 0 ;;
                    *' delete networkpolicy default-deny-egress')
                        [[ "$fault" == managed ]] && return 0
                        printf 'denied request: AgentHive manages this NetworkPolicy.' >&2; return 1 ;;
                    *' delete networkpolicy smoke-ingress') [[ "$fault" != ingressdelete ]] ;;
                    *) return 1 ;;
                esac
            }
            run_restricted_sandbox_guard_row
            rm -f "$_restored" "$NETWORK_POLICY_BACKUP_FILE"
            printf '%s\n' "${RESULTS[@]}"
        )
        if [[ "$got" == "| restricted-sandbox-guard | "*"$want"* && "$got" != *$'\n'* ]]; then
            printf 'PASS sandbox guard row: %s\n' "${fault:-good case}"
            count=$((count + 1))
        else
            selftest_fail "sandbox guard row (${fault:-good case}): want '$want', got: $got"
        fi
    }
    _guard_case '' 'PASS |'
    _guard_case set 'could not set Restricted'
    _guard_case create 'create failed: boom'
    _guard_case health 'health check failed'
    _guard_case nolabel 'label: egress-locked is "", want "true"'
    _guard_case exec 'egress create: failed for another reason: error: unable'
    _guard_case egress 'egress create: was accepted'
    _guard_case managed 'managed delete: was accepted'
    _guard_case ingress 'ingress create: denied'
    _guard_case ingressdelete 'ingress delete:'
    _guard_case restore 'could not restore network policy settings'
    _guard_case staylabel 'is still "true" after the restore'

    # ---- egress-proxy: one good run, a cluster without the proxy, and one bad run per check ----
    _proxy_case() {
        # $1: fault to inject; $2: text the result row must contain
        local fault=$1 want=$2 got
        got=$(
            RESULTS=(); FAILURES=0; PREFIX=st; AH=http://unused; EGRESS_PROXY_TRIES=1; NETWORK_POLICY_BACKUP_FILE=""
            _proxied=$(mktemp "${TMPDIR:-/tmp}/release-smoke-proxy.XXXXXX"); printf true >"$_proxied"
            sleep() { :; }
            ah_curl_short() {
                case "$1" in
                    */network-policy) printf '{"mode":"open","ingressFrom":["a"],"agentEgress":"restricted","egressProxyMode":"off","egressProxy":{"installed":%s}}' "$([[ "$fault" == absent ]] && echo false || echo true)" ;;
                    */network) [[ "$fault" == applied ]] && printf '{"egressProxy":{"applied":false}}' || printf '{"egressProxy":{"applied":%s}}' "$(cat "$_proxied")" ;;
                esac
            }
            ah_curl_wait() {
                local body="" mode
                case "$*" in
                    */restart*) [[ "$fault" == restart ]] && { printf 500; return; }; [[ "$fault" == stays ]] || printf false >"$_proxied"; printf 200; return ;;
                    */api/instances/*) [[ "$*" == *'{"egressProxy":false}'* ]] && printf 202 || printf 400; return ;;
                esac
                if [[ "${*: -1}" == '@-' ]]; then body=$(cat); else body=$(cat "$NETWORK_POLICY_BACKUP_FILE"); fi
                mode=$(jq -r '"\(.egressProxyMode) \(.agentEgress) \(.ingressFrom[0])"' <<<"$body")
                case "$mode" in
                    'optional open a') [[ "$fault" == set ]] && printf 500 || printf 200 ;;
                    'off restricted a') [[ "$fault" == restore ]] && printf 500 || printf 200 ;;
                    *) printf 400 ;;
                esac
            }
            create_instance() { [[ "$fault" != create && "$1" == *'"egressProxy": true'* ]] && printf '{"spec":{"id":"p1"}}'; }
            create_failure_detail() { printf 'boom'; }
            check_health() { [[ "$fault" != health ]]; }
            cleanup_row_ids() { return 0; }
            kubectl() {
                case "$*" in
                    'get pods '*jsonpath*) printf 'p1-0'; return 0 ;;
                    'get pods '*) printf '{"items":[]}'; return 0 ;;
                esac
                if [[ "$(cat "$_proxied")" == true ]]; then
                    case "$fault" in
                        exec) printf 'error: unable to upgrade connection' >&2; return 1 ;;
                        variable) printf 'unset 200 000 403' ;;
                        web) printf 'set 502 000 403' ;;
                        direct) printf 'set 200 200 403' ;;
                        private) printf 'set 200 000 200' ;;
                        *) printf 'set 200 000 403' ;;
                    esac
                else
                    case "$fault" in
                        leftover) printf 'set 200 200 000' ;;
                        locked) printf 'unset 000 000 000' ;;
                        *) printf 'unset 200 200 000' ;;
                    esac
                fi
            }
            run_egress_proxy_row
            rm -f "$_proxied" "$NETWORK_POLICY_BACKUP_FILE"
            printf '%s\n' "${RESULTS[@]}"
        )
        if [[ "$got" == "| egress-proxy | "*"$want"* && "$got" != *$'\n'* ]]; then
            printf 'PASS egress proxy row: %s\n' "${fault:-good case}"
            count=$((count + 1))
        else
            selftest_fail "egress proxy row (${fault:-good case}): want '$want', got: $got"
        fi
    }
    _proxy_case '' 'PASS |'
    _proxy_case absent 'SKIP'
    _proxy_case set 'could not set the proxy mode Optional'
    _proxy_case create 'create failed: boom'
    _proxy_case health 'health check failed'
    _proxy_case applied 'on: egressProxy.applied is false'
    _proxy_case exec 'on: error: unable'
    _proxy_case variable 'on: HTTPS_PROXY is not set'
    _proxy_case web 'on: web through the proxy: HTTP 502'
    _proxy_case direct 'on: web without the proxy: HTTP 200'
    _proxy_case private 'on: private address: HTTP 200'
    _proxy_case restart 'off: restart: HTTP 500'
    _proxy_case stays 'off: egressProxy.applied is true'
    _proxy_case leftover 'off: HTTPS_PROXY is still set'
    _proxy_case locked 'off: web without the proxy: HTTP 000'
    _proxy_case restore 'could not restore network policy settings'
    unset -f _guard_case

    printf '\nSelf-tests: %s passed, %s failure(s)\n' "$count" "$_st_fails"
    (( _st_fails == 0 )) || return 1
}

# select_prev_tag_from_list selects the highest stable v* tag strictly below
# the running version from a canned list (for self-testing).
select_prev_tag_from_list() {
    local running=$1 tags=$2
    local running_ver="${running#v}"
    running_ver=$(printf '%s' "$running_ver" | sed -E 's/^sha-.*/0.0.0/; s/-rc\.[0-9]+$//')
    local result=""
    while IFS= read -r tag; do
        [[ "$tag" == v* ]] || continue
        [[ "$tag" == *"-rc"* ]] && continue
        local tag_ver="${tag#v}"
        tag_ver=$(printf '%s' "$tag_ver" | sed -E 's/-rc\.[0-9]+$//')
        [[ "$tag_ver" == "$running_ver" ]] && continue
        result="$tag"
    done < <(printf '%s\n' "$tags" | sort -V)
    printf '%s' "$result"
}

# ---- Argument parsing ----

parse_args() {
    while (($#)); do
        case "$1" in
            --kubeconfig) (($# >= 2)) || die 'missing --kubeconfig value'; KUBECONFIG_PATH=$2; shift 2 ;;
            --cluster-name) (($# >= 2)) || die 'missing --cluster-name value'; CLUSTER_NAME=$2; shift 2 ;;
            --namespace) (($# >= 2)) || die 'missing --namespace value'; NAMESPACE=$2; shift 2 ;;
            --rows) (($# >= 2)) || die 'missing --rows value'; ROWS=$2; shift 2 ;;
            --prefix) (($# >= 2)) || die 'missing --prefix value'; PREFIX=$2; shift 2 ;;
            --phase) (($# >= 2)) || die 'missing --phase value'; PHASE=$2; shift 2 ;;
            --state) (($# >= 2)) || die 'missing --state value'; STATE_FILE=$2; shift 2 ;;
            --prev-tag) (($# >= 2)) || die 'missing --prev-tag value'; PREV_TAG=$2; shift 2 ;;
            --local-port) (($# >= 2)) || die 'missing --local-port value'; LOCAL_PORT=$2; shift 2 ;;
            --ssh-credential) (($# >= 2)) || die 'missing --ssh-credential value'; SSH_CREDENTIAL=$2; shift 2 ;;
            --llm-credential) (($# >= 2)) || die 'missing --llm-credential value'; LLM_CREDENTIAL=$2; shift 2 ;;
            --llm-key-env) (($# >= 2)) || die 'missing --llm-key-env value'; LLM_KEY_ENV=$2; shift 2 ;;
            --recover-timeout) (($# >= 2)) || die 'missing --recover-timeout value'; RECOVER_TIMEOUT=$2; shift 2 ;;
            --delete-record-timeout) (($# >= 2)) || die 'missing --delete-record-timeout value'; DELETE_RECORD_TIMEOUT=$2; shift 2 ;;
            --request-timeout) (($# >= 2)) || die 'missing --request-timeout value'; REQUEST_TIMEOUT=$2; shift 2 ;;
            --self-test) run_self_test; exit $? ;;
            --test-force-degraded) TEST_FORCE_DEGRADED=true; shift ;;
            --test-create-pending-error) TEST_CREATE_PENDING_ERROR=true; shift ;;
            --help) usage; exit 0 ;;
            *) die "unknown argument: $1" ;;
        esac
    done
    [[ "$PHASE" == all || "$PHASE" == pre-upgrade || "$PHASE" == post-upgrade || "$PHASE" == cleanup ]] || die "invalid phase: $PHASE"
}

# ---- Main ----

main() {
    parse_args "$@"
    validate_rows || die 'invalid --rows; see above'
    if [[ -n "${KUBERNETES_SERVICE_HOST:-}" && -z "$KUBECONFIG_PATH" ]]; then
        die 'KUBERNETES_SERVICE_HOST is set and --kubeconfig was not given; refusing in-cluster credentials'
    fi
    check_guards
    make_state
    CREATE_FAILURE_FILE=$(mktemp "${TMPDIR:-/tmp}/release-smoke-create-failure.XXXXXX")
    chmod 600 "$CREATE_FAILURE_FILE"
    trap cleanup EXIT INT TERM
    init_port_forward
    start_port_forward || die "port-forward failed; see ${TMPDIR:-/tmp}/release-smoke-pf.log"
    ah_curl_short "$AH/healthz" >/dev/null || die 'AgentHive API is not reachable through the port-forward'
    CONTROLLER_START_SNAPSHOT=$(capture_controller_snapshot) || CONTROLLER_START_SNAPSHOT=""
    check_prefix_unused

    if [[ "$PHASE" == all && ( ",$ROWS," == *,all,* || "$ROWS" == all || "$ROWS" == *create-opencode-browser-* || "$ROWS" == *create-claude-browser-* || "$ROWS" == *create-codex-browser-* || "$ROWS" == *create-pi-browser-* || "$ROWS" == *create-task* || "$ROWS" == *upgrade-rerender* ) ]]; then
        if ! prepare_smoke_custom_skill; then
            die 'could not prepare temporary smoke-custom Harness skill'
        fi
    fi

    if [[ "$PHASE" == pre-upgrade ]]; then
        # Pre-upgrade creates agents, saves manifests, and exits.
        # Agents that failed (no Helm release) are kept for post-upgrade recovery.
        # An aborted pre-upgrade (error before rows finish, Ctrl-C, die) still
        # cleans up everything through the trap. Only the normal end disarms it.

        for agent in opencode claude codex; do
            create_repo_row "create-$agent-browser-off" "$agent" false || true
        done
        run_capability_row create-buildkit buildkit opencode || true

        # Save helm manifests and classify IDs into ids (has release) / recoverIds (no release).
        local id manifest_dir
        manifest_dir=$(mktemp -d "${TMPDIR:-/tmp}/release-smoke-manifests.XXXXXX")
        chmod 700 "$manifest_dir"
        # Save manifest for each ID so post-upgrade can diff against it.
        while IFS= read -r id; do
            [[ -n "$id" ]] || continue
            local ns="hive-$id"
            local mf
            mf=$(mktemp "${manifest_dir}/${id}-manifest.XXXXXX")
            chmod 600 "$mf"
            if helm get manifest "hive-$id" -n "$ns" >"$mf" 2>/dev/null; then
                : # manifest saved, will be classified below
            else
                rm -f "$mf"
            fi
        done < <(jq -r '.ids[]?' "$STATE_PATH" 2>/dev/null || true)
        # Classify using the extracted function.
        _pre_upgrade_healthy() {
            local _id=$1 _phase
            compgen -G "${manifest_dir}/${_id}-manifest.*" >/dev/null || return 1
            _phase=$(ah_curl_short "$AH/api/instances/$_id" 2>/dev/null | jq -r '.phase // empty' 2>/dev/null || true)
            [[ "$_phase" == Running || "$_phase" == Succeeded ]]
        }
        classify_state_ids "$STATE_PATH" _pre_upgrade_healthy
        # Attach manifest dir to state.
        local tmp
        tmp=$(mktemp)
        jq --arg md "$manifest_dir" '.manifestDir = $md' "$STATE_PATH" >"$tmp"
        mv "$tmp" "$STATE_PATH"

        # Print kept failed agents.
        while IFS= read -r id; do
            printf 'kept for post-upgrade recovery: %s\n' "$id"
        done < <(jq -r '.recoverIds[]?' "$STATE_PATH" 2>/dev/null || true)
        local _total_ids
        _total_ids=$(jq '.ids | length' "$STATE_PATH")
        local _total_recover
        _total_recover=$(jq '.recoverIds | length' "$STATE_PATH")
        if ((_total_recover > 0 || _total_ids > 0)); then
            printf 'State file %s is needed for --phase post-upgrade or --phase cleanup\n' "$STATE_PATH"
        fi

        trap - EXIT INT TERM
        CONTROLLER_END_SNAPSHOT=$(capture_controller_snapshot) || CONTROLLER_END_SNAPSHOT=""
        append_controller_restarts_summary
        stop_port_forward
        TABLE_PRINTED=true
        render_results
        printf 'State file: %s\n' "$STATE_PATH"
        return "$FAILURES"
    fi

    if [[ "$PHASE" == post-upgrade ]]; then
        local id instance manifest_dir start_row row_start
        manifest_dir=$(jq -r '.manifestDir // empty' "$STATE_PATH" 2>/dev/null || true)

        # Recover rows: for IDs in recoverIds, poll until Running (controller retries).
        while IFS= read -r id; do
            [[ -n "$id" ]] || continue
            row_start=$SECONDS
            local phase elapsed=0 last_error=""
            # Poll GET /api/instances/<id> until phase=Running.
            while ((elapsed < RECOVER_TIMEOUT)); do
                instance=$(ah_curl_short "$AH/api/instances/$id" 2>/dev/null) || { last_error="API error"; break; }
                phase=$(jq -r '.phase // empty' <<<"$instance")
                if [[ "$phase" == Running ]]; then
                    break
                fi
                last_error="phase=$phase"
                sleep 5
                elapsed=$((elapsed + 5))
            done
            if [[ "$phase" != Running ]]; then
                # Try one POST /update?wait=true as last resort.
                local update_http
                update_http=$(ah_curl_wait -o "${TMPDIR:-/tmp}/ah-recover-update-$$.json" -w '%{http_code}' \
                    -X POST "$AH/api/instances/$id/update?wait=true" \
                    -H 'Content-Type: application/json') || true
                if [[ "$update_http" == "200" ]]; then
                    instance=$(cat "${TMPDIR:-/tmp}/ah-recover-update-$$.json" 2>/dev/null) || true
                    rm -f "${TMPDIR:-/tmp}/ah-recover-update-$$.json"
                    phase=$(jq -r '.phase // empty' <<<"${instance:-"{}"}")
                fi
                if [[ "$phase" == Running ]]; then
                    fail_row "post-upgrade-recover" "$((SECONDS-row_start))s" "recovered only after Update, ${elapsed}s elapsed"
                else
                    fail_row "post-upgrade-recover" "$((SECONDS-row_start))s" "timeout ${elapsed}s, last $last_error"
                fi
                continue
            fi
            # Running — run checks: PSA, clone.
            local agent_psa_exp agent_psa_act agent_cloneOk
            agent_psa_act=$(kubectl get namespace "hive-$id" -o jsonpath='{.metadata.labels.pod-security\.kubernetes\.io/enforce}' 2>/dev/null || echo 'none')
            local agent_browser
            agent_browser=$(jq -r '.spec.capabilities.browser != null' <<<"$instance")
            if [[ "$agent_browser" == "true" ]]; then
                agent_psa_exp=baseline
            else
                agent_psa_exp=restricted
            fi
            agent_cloneOk=true
            if [[ -n $(jq -r '.cloneTargets[0].path // empty' <<<"$instance") ]]; then
                if ! check_clone "$id"; then
                    agent_cloneOk=false
                fi
            fi
            if [[ "$agent_psa_act" != "$agent_psa_exp" || "$agent_cloneOk" != true ]]; then
                fail_row "post-upgrade-recover" "$((SECONDS-row_start))s" "recovered in ${elapsed}s, PSA=$agent_psa_act (expected $agent_psa_exp), clone=${agent_cloneOk}"
            else
                pass_row "post-upgrade-recover" "$((SECONDS-row_start))s" "recovered in ${elapsed}s, PSA=$agent_psa_act, clone clean"
            fi
        done < <(jq -r '.recoverIds[]?' "$STATE_PATH" 2>/dev/null || true)

        # Update each agent from the state file, then run full checks.
        while IFS= read -r id; do
            [[ -n "$id" ]] || continue
            row_start=$SECONDS
            local http_code
            http_code=$(ah_curl_wait -o "${TMPDIR:-/tmp}/ah-update-$$.json" -w '%{http_code}' \
                -X POST "$AH/api/instances/$id/update?wait=true" \
                -H 'Content-Type: application/json')
            if [[ "$http_code" != 200 ]]; then
                fail_row "post-upgrade-update" "$((SECONDS-row_start))s" "Update returned $http_code"
                rm -f "${TMPDIR:-/tmp}/ah-update-$$.json"
                continue
            fi
            instance=$(cat "${TMPDIR:-/tmp}/ah-update-$$.json")
            rm -f "${TMPDIR:-/tmp}/ah-update-$$.json"
            instance=$(wait_buildkit_ready "$id" "$instance") || {
                fail_row "post-upgrade-update" "$((SECONDS-row_start))s" "could not GET instance while BuildKit became ready"
                continue
            }
            if [[ $(jq -r '.phase' <<<"$instance") != Running ]]; then
                fail_row "post-upgrade-update" "$((SECONDS-row_start))s" "phase=$(jq -r '.phase' <<<"$instance") after Update"
                continue
            fi
            # Check PSA label on the instance namespace (review round 2, point 5).
            local agent_psa_exp agent_psa_act agent_cloneOk pruned_rem
            agent_psa_act=$(kubectl get namespace "hive-$id" -o jsonpath='{.metadata.labels.pod-security\.kubernetes\.io/enforce}' 2>/dev/null || echo 'none')
            # Determine expected PSA: browser capability instances get baseline, others get restricted.
            local agent_browser
            agent_browser=$(jq -r '.spec.capabilities.browser != null' <<<"$instance")
            if [[ "$agent_browser" == "true" ]]; then
                agent_psa_exp=baseline
            else
                agent_psa_exp=restricted
            fi
            agent_cloneOk=true
            if [[ -n $(jq -r '.cloneTargets[0].path // empty' <<<"$instance") ]]; then
                if ! check_clone "$id"; then
                    agent_cloneOk=false
                fi
            fi
            # Prune check against saved pre-upgrade manifest (review round 2, point 5).
            pruned_rem=0
            if [[ -n "$manifest_dir" && -d "$manifest_dir" ]]; then
                local old_mf new_mf old_set new_set resource kind name
                old_mf=$(find "$manifest_dir" -name "${id}-manifest.*" 2>/dev/null | head -1)
                if [[ -n "$old_mf" && -f "$old_mf" ]]; then
                    new_mf=$(mktemp)
                    helm get manifest "hive-$id" -n "hive-$id" >"$new_mf" 2>/dev/null || true
                    old_set=$(manifest_resources "$old_mf")
                    new_set=$(manifest_resources "$new_mf")
                    while IFS= read -r resource; do
                        [[ -n "$resource" ]] || continue
                        kind=${resource%%/*}
                        name=${resource#*/}
                        if ! grep -Fxq "$resource" <<<"$new_set"; then
                            if kubectl get "$kind" "$name" -n "hive-$id" >/dev/null 2>&1; then
                                pruned_rem=$((pruned_rem + 1))
                            fi
                        fi
                    done <<<"$old_set"
                    rm -f "$new_mf"
                fi
            fi
            if ((pruned_rem > 0)); then
                fail_row "post-upgrade-update" "$((SECONDS-row_start))s" "$pruned_rem pruned objects remain"
                continue
            fi
            if [[ "$agent_psa_act" != "$agent_psa_exp" ]]; then
                fail_row "post-upgrade-update" "$((SECONDS-row_start))s" "PSA=$agent_psa_act expected $agent_psa_exp"
                continue
            fi
            if [[ "$agent_cloneOk" != true ]]; then
                fail_row "post-upgrade-update" "$((SECONDS-row_start))s" 'clone check failed'
                continue
            fi
            pass_row "post-upgrade-update" "$((SECONDS-row_start))s" "Running, PSA=$agent_psa_act, prune clean, clone=${agent_cloneOk:-ok}"
        done < <(jq -r '.ids[]?' "$STATE_PATH" 2>/dev/null || true)

        # Run update-all.
        run_update_all || true

        # Run delete row (review point 7).
        run_delete_row || true

        # Cleanup manifest dir.
        if [[ -n "$manifest_dir" && -d "$manifest_dir" ]]; then
            rm -rf "$manifest_dir"
        fi

        CONTROLLER_END_SNAPSHOT=$(capture_controller_snapshot) || CONTROLLER_END_SNAPSHOT=""
        append_controller_restarts_summary
        TABLE_PRINTED=true
        render_results
        return "$FAILURES"
    fi

    if [[ "$PHASE" == cleanup ]]; then
        # Cleanup phase: delete every agent in ids + recoverIds, remove manifest dir.
        local manifest_dir
        manifest_dir=$(jq -r '.manifestDir // empty' "$STATE_PATH" 2>/dev/null || true)
        local cleanup_ids=()
        while IFS= read -r id; do
            [[ -n "$id" ]] || continue
            cleanup_ids+=("$id")
        done < <(jq -r '.ids[]?' "$STATE_PATH" 2>/dev/null || true)
        while IFS= read -r id; do
            [[ -n "$id" ]] || continue
            cleanup_ids+=("$id")
        done < <(jq -r '.recoverIds[]?' "$STATE_PATH" 2>/dev/null || true)
        if ((${#cleanup_ids[@]} == 0)); then
            printf 'No agents to clean up.\n'
        else
            for id in "${cleanup_ids[@]}"; do
                printf 'deleting: %s\n' "$id"
                delete_instance_via_api "$id" 120 || true
            done
        fi
        # Remove manifest dir.
        if [[ -n "$manifest_dir" && -d "$manifest_dir" ]]; then
            rm -rf "$manifest_dir"
            printf 'Removed manifest dir: %s\n' "$manifest_dir"
        fi
        stop_port_forward
        printf 'State file: %s\n' "$STATE_PATH"
        return 0
    fi

    # Full run (PHASE=all).
    local row
    if [[ "$ROWS" == all ]]; then
        ROWS='create-opencode-browser-off,create-opencode-browser-on,create-claude-browser-off,create-claude-browser-on,create-codex-browser-off,create-codex-browser-on,create-pi-browser-off,create-pi-browser-on,create-buildkit,create-registry,create-sandbox,create-telegram,create-codeserver,create-terminal,create-task,edit-restart,stop-start,create-empty-settings,restricted-no-presets,restricted-sandbox-guard,egress-proxy,upgrade-rerender,update-all,auth-none,auth-local,delete'
    fi
    IFS=, read -r -a selected <<<"$ROWS"
    for row in "${selected[@]}"; do
        CURRENT_ROW="$row"
        run_row "$row"
        CURRENT_ROW=""
    done
    CONTROLLER_END_SNAPSHOT=$(capture_controller_snapshot) || CONTROLLER_END_SNAPSHOT=""
    append_controller_restarts_summary
    append_controller_panic_summary
    append_controller_rbac_summary
    TABLE_PRINTED=true
    render_results
    ((FAILURES == 0))
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
    main "$@"
fi
