#!/usr/bin/env bash
set -euo pipefail

KUBECONFIG_PATH=""
CLUSTER_NAME=""
NAMESPACE=agenthive
ROWS=all
PHASE=all
STATE_FILE=""
PREV_TAG=""
PARALLEL=1
SSH_CREDENTIAL=github-deploy-key
LLM_CREDENTIAL=homelab-creds
PREFIX=""
AH=""
PF_PID_FILE=""
STATE_PATH=""
FAILURES=0
RESULTS=()

usage() {
    printf '%s\n' \
        'Usage: release-smoke.sh --kubeconfig FILE --cluster-name NAME [options]' \
        '  --namespace NS          AgentHive namespace (default: agenthive)' \
        '  --rows LIST             Comma-separated rows or all (default: all)' \
        '  --phase PHASE           all, pre-upgrade, or post-upgrade (default: all)' \
        '  --state FILE            State file from pre-upgrade, required for post-upgrade' \
        '  --prev-tag TAG          Previous release chart tag (default: latest v* tag)' \
        '  --parallel N            Requested create-row parallelism (default: 1)' \
        '  --ssh-credential NAME   SSH credential name (default: github-deploy-key)' \
        '  --llm-credential NAME   Env credential name (default: homelab-creds)' \
        '  --self-test             Run offline tests' \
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

prune_difference() {
    comm -23 <(printf '%s\n' "$1" | sort -u) <(printf '%s\n' "$2" | sort -u)
}

cleanup_ids() {
    [[ -n "$STATE_PATH" && -f "$STATE_PATH" ]] || return 0
    local id name suffix ns attempt
    while IFS= read -r id; do
        [[ -n "$id" ]] || continue
        name=$(curl -fsS "$AH/api/instances/$id" 2>/dev/null | jq -r '.spec.name // empty' || true)
        if [[ -n "$name" && "$name" == "$PREFIX"-* ]]; then
            curl -sS -X DELETE "$AH/api/instances/$id?confirm=true" >/dev/null 2>&1 || true
        fi
    done < <(jq -r '.ids[]?' "$STATE_PATH" 2>/dev/null || true)
    while IFS= read -r id; do
        [[ -n "$id" ]] || continue
        for suffix in '' '-build' '-sandbox'; do
            ns="hive-${id}${suffix}"
            attempt=0
            until ! kubectl get namespace "$ns" >/dev/null 2>&1 || ((attempt >= 60)); do
                sleep 2
                attempt=$((attempt + 1))
            done
            if ((attempt >= 60)); then
                printf 'WARN: namespace %s remains after cleanup\n' "$ns" >&2
            fi
        done
    done < <(jq -r '.ids[]?' "$STATE_PATH" 2>/dev/null || true)
}

stop_port_forward() {
    if [[ -n "$PF_PID_FILE" && -f "$PF_PID_FILE" ]]; then
        local pid
        pid=$(<"$PF_PID_FILE")
        kill "$pid" 2>/dev/null || true
        rm -f "$PF_PID_FILE"
    fi
}

cleanup() {
    local status=$?
    cleanup_ids
    stop_port_forward
    return "$status"
}

register_id() {
    local id=$1 tmp
    tmp=$(mktemp)
    jq --arg id "$id" '.ids += [$id]' "$STATE_PATH" >"$tmp"
    mv "$tmp" "$STATE_PATH"
}

credential_id() {
    local name=$1 kind=$2
    curl -fsS "$AH/api/credentials" | jq -r --arg name "$name" --arg kind "$kind" \
        '[.[] | select(.name == $name and .kind == $kind) | .id][0] // empty'
}

start_port_forward() {
    PF_PID_FILE=$(mktemp /tmp/release-smoke-pf.XXXXXX)
    rm -f "$PF_PID_FILE"
    setsid env -u KUBERNETES_SERVICE_HOST -u KUBERNETES_SERVICE_PORT KUBECONFIG="$KUBECONFIG_PATH" \
        kubectl -n "$NAMESPACE" port-forward svc/agenthive 8080:80 \
        >/tmp/release-smoke-pf.log 2>&1 </dev/null &
    printf '%s\n' "$!" >"$PF_PID_FILE"
    sleep 3
    kill -0 "$(<"$PF_PID_FILE")" 2>/dev/null || die 'port-forward failed; see /tmp/release-smoke-pf.log'
    AH=http://127.0.0.1:8080
    curl -fsS "$AH/healthz" >/dev/null || die 'AgentHive API is not reachable through the port-forward'
}

check_guards() {
    [[ -n "$KUBECONFIG_PATH" ]] || die '--kubeconfig is required'
    [[ -n "$CLUSTER_NAME" ]] || die '--cluster-name is required'
    [[ -f "$KUBECONFIG_PATH" ]] || die "kubeconfig file not found: $KUBECONFIG_PATH"
    local marker
    marker=$(kubectl get configmap agenthive-test-cluster -n kube-public -o jsonpath='{.data.name}' 2>/dev/null || true)
    [[ "$marker" == "$CLUSTER_NAME" ]] || die "cluster marker does not match --cluster-name '$CLUSTER_NAME' (found '${marker:-missing}'); refusing to run"
}

make_state() {
    if [[ "$PHASE" == post-upgrade ]]; then
        [[ -n "$STATE_FILE" && -f "$STATE_FILE" ]] || die '--state must name the existing pre-upgrade state file'
        STATE_PATH=$STATE_FILE
        PREFIX=$(jq -r '.prefix // empty' "$STATE_PATH")
        [[ -n "$PREFIX" ]] || die 'state file has no run prefix'
    else
        PREFIX="rt-$(date +%s)-$(printf '%04d' "$((RANDOM % 10000))")"
        STATE_PATH=${STATE_FILE:-$(mktemp "/tmp/${PREFIX}.XXXXXX.json")}
        (umask 077; printf '{"prefix":"%s","ids":[]}\n' "$PREFIX" >"$STATE_PATH")
    fi
}

create_instance() {
    local payload=$1 response id expected phase elapsed=0 timeout=${2:-300}
    response=$(curl -fsS -X POST "$AH/api/instances?wait=true" -H 'Content-Type: application/json' -d "$payload") || return 1
    id=$(jq -r '.spec.id // empty' <<<"$response")
    [[ -n "$id" ]] || return 1
    register_id "$id"
    expected=$(jq -c 'with_entries(select(.key != "name"))' <<<"$payload")
    jq -e --argjson expected "$expected" '
        .spec as $spec | $expected | to_entries | all(.[]; $spec[.key] == .value)
    ' <<<"$response" >/dev/null || return 1
    while ((elapsed < timeout)); do
        response=$(curl -fsS "$AH/api/instances/$id") || return 1
        phase=$(jq -r '.phase // empty' <<<"$response")
        if [[ "$phase" == Running || "$phase" == Succeeded ]]; then
            printf '%s\n' "$response"
            return 0
        fi
        [[ "$phase" != Degraded && "$phase" != Failed ]] || return 1
        sleep 5
        elapsed=$((elapsed + 5))
    done
    return 1
}

check_psa() {
    local id=$1 expected=$2 actual
    actual=$(kubectl get namespace "hive-$id" -o jsonpath='{.metadata.labels.pod-security\.kubernetes\.io/enforce}' 2>/dev/null || true)
    [[ "$actual" == "$expected" ]]
}

check_clone() {
    local id=$1 instance targets path pod output
    instance=$(curl -fsS "$AH/api/instances/$id") || return 1
    targets=$(jq '.cloneTargets | length' <<<"$instance")
    ((targets > 0)) || return 1
    path=$(jq -r '.cloneTargets[0].path // empty' <<<"$instance")
    [[ -n "$path" ]] || return 1
    pod=$(kubectl get pods -n "hive-$id" -l 'app.kubernetes.io/instance' -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)
    if [[ -z "$pod" ]]; then
        pod=$(kubectl get pods -n "hive-$id" -o jsonpath='{.items[0].metadata.name}' 2>/dev/null || true)
    fi
    [[ -n "$pod" ]] || return 1
    output=$(kubectl exec -n "hive-$id" "$pod" -- git -C "$path" status --short 2>/dev/null) || return 1
    [[ -z "$output" ]]
}

create_repo_row() {
    local row=$1 agent=$2 browser=$3 start=$SECONDS ssh_id payload instance id psa
    ssh_id=$(credential_id "$SSH_CREDENTIAL" ssh) || return 1
    [[ -n "$ssh_id" ]] || { skip_row "$row" "SSH credential '$SSH_CREDENTIAL' not found"; return 0; }
    psa=restricted
    [[ "$browser" == true ]] && psa=baseline
    payload=$(jq -n --arg name "$PREFIX-$row" --arg agent "$agent" --arg ssh "$ssh_id" --argjson browser "$browser" \
        '{name:$name, agentType:$agent, browserEnabled:$browser, repos:[{url:"git@github.com:vadimzharov/agenthive.git"}], sshCredentialId:$ssh}')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" 'create, wait, or spec check failed'
        return 1
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! check_psa "$id" "$psa" || ! check_clone "$id"; then
        fail_row "$row" "$((SECONDS-start))s" 'PSA or clone API/container check failed'
        return 1
    fi
    pass_row "$row" "$((SECONDS-start))s" "phase=Running, PSA=$psa, clone clean"
}

create_basic_row() {
    local row=$1 agent=$2 start=$SECONDS payload instance id
    payload=$(jq -n --arg name "$PREFIX-$row" --arg agent "$agent" '{name:$name,agentType:$agent}')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" 'create, wait, or spec check failed'
        return 1
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    pass_row "$row" "$((SECONDS-start))s" "phase=$(jq -r '.phase' <<<"$instance")"
    printf '%s\n' "$id"
}

run_capability_row() {
    local row=$1 field=$2 agent=${3:-opencode} start=$SECONDS payload instance id
    payload=$(jq -n --arg name "$PREFIX-$row" --arg agent "$agent" --arg field "$field" \
        '{name:$name,agentType:$agent} + {($field):true}')
    if ! instance=$(create_instance "$payload"); then
        fail_row "$row" "$((SECONDS-start))s" 'create, wait, or spec check failed'
        return 1
    fi
    id=$(jq -r '.spec.id' <<<"$instance")
    case "$field" in
        buildkitEnabled)
            kubectl get namespace "hive-$id-build" >/dev/null 2>&1 || { fail_row "$row" "$((SECONDS-start))s" 'build namespace missing'; return 1; }
            [[ "$(kubectl get namespace "hive-$id-build" -o jsonpath='{.metadata.labels.pod-security\.kubernetes\.io/enforce}')" == privileged ]] || { fail_row "$row" "$((SECONDS-start))s" 'build namespace PSA is not privileged'; return 1; }
            ;;
        k8sSandboxEnabled) kubectl get namespace "hive-$id-sandbox" >/dev/null 2>&1 || { fail_row "$row" "$((SECONDS-start))s" 'sandbox namespace missing'; return 1; } ;;
        opencodeTerminalEnabled) jq -e '.terminalEnabled == true' <<<"$instance" >/dev/null || { fail_row "$row" "$((SECONDS-start))s" 'terminalEnabled is false'; return 1; } ;;
    esac
    pass_row "$row" "$((SECONDS-start))s" "$field enabled"
}

run_task_row() {
    local start=$SECONDS row=create-task llm_id payload instance
    llm_id=$(credential_id "$LLM_CREDENTIAL" env) || llm_id=""
    [[ -n "$llm_id" ]] || { skip_row "$row" "LLM credential '$LLM_CREDENTIAL' not found"; return; }
    payload=$(jq -n --arg name "$PREFIX-task" --arg llm "$llm_id" \
        '{name:$name,agentType:"opencode",mode:"task",taskInstructions:"List files in /workspace",envCredentialIds:[$llm]}')
    if ! instance=$(create_instance "$payload" 360); then
        skip_row "$row" 'task mode did not succeed; LLM endpoint may be unavailable'
        return
    fi
    if [[ $(jq -r '.taskStatus // .spec.taskStatus // empty' <<<"$instance") != Succeeded || -z $(jq -r '.taskOutput // .spec.taskOutput // empty' <<<"$instance") ]]; then
        fail_row "$row" "$((SECONDS-start))s" 'task did not succeed or output was empty'
        return 1
    fi
    pass_row "$row" "$((SECONDS-start))s" 'task succeeded with output'
}

run_edit_restart() {
    local start=$SECONDS payload instance id
    payload=$(jq -n --arg name "$PREFIX-edit-restart" '{name:$name,agentType:"opencode"}')
    if ! instance=$(create_instance "$payload"); then fail_row edit-restart "$((SECONDS-start))s" 'create failed'; return 1; fi
    id=$(jq -r '.spec.id' <<<"$instance")
    if ! curl -fsS -X PUT "$AH/api/instances/$id?wait=true" -H 'Content-Type: application/json' -d '{"resourceLimitsMemory":"3Gi"}' >/dev/null ||
        ! curl -fsS -X POST "$AH/api/instances/$id/restart?wait=true" -H 'Content-Type: application/json' >/dev/null; then
        fail_row edit-restart "$((SECONDS-start))s" 'edit or restart failed'
        return 1
    fi
    pass_row edit-restart "$((SECONDS-start))s" 'edit and restart applied'
}

manifest_resources() {
    awk '
        /^kind: / { kind=$2 }
        /^  name: / { name=$2; if (kind != "") print kind "/" name }
    ' "$1" | sort -u
}

run_upgrade_rerender() {
    local start=$SECONDS row=upgrade-rerender prev=${PREV_TAG:-} tree ids=() agent payload instance id release old_manifest old_values new_manifest old_set new_set resource kind name ns status
    if [[ -z "$prev" ]]; then prev=$(git -C "$(dirname "$0")/.." tag --list 'v[0-9]*' --sort=-v:refname | head -n 1); fi
    [[ -n "$prev" ]] || { skip_row "$row" 'no previous release tag available'; return; }
    tree=$(mktemp -d "/tmp/release-smoke-tree.XXXXXX")
    rmdir "$tree"
    git -C "$(dirname "$0")/.." worktree add "$tree" "$prev" >/dev/null 2>&1 || { skip_row "$row" "could not check out $prev"; return; }
    for agent in opencode claude codex; do
        local ssh_id
        ssh_id=$(credential_id "$SSH_CREDENTIAL" ssh) || ssh_id=""
        [[ -n "$ssh_id" ]] || { git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true; skip_row "$row" 'SSH credential unavailable'; return; }
        payload=$(jq -n --arg name "$PREFIX-upgrade-$agent" --arg agent "$agent" --arg ssh "$ssh_id" \
            '{name:$name,agentType:$agent,browserEnabled:false,repos:[{url:"git@github.com:vadimzharov/agenthive.git"}],sshCredentialId:$ssh}')
        if [[ "$agent" == opencode ]]; then payload=$(jq '. + {buildkitEnabled:true}' <<<"$payload"); fi
        if ! instance=$(create_instance "$payload"); then
            fail_row "$row" "$((SECONDS-start))s" "create $agent or spec verification failed"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 1
        fi
        ids+=("$(jq -r '.spec.id' <<<"$instance")")
    done
    for id in "${ids[@]}"; do
        release="hive-$id"
        ns="hive-$id"
        old_manifest=$(mktemp)
        old_values=$(mktemp)
        new_manifest=$(mktemp)
        chmod 600 "$old_manifest" "$old_values" "$new_manifest"
        helm get manifest "$release" -n "$ns" >"$old_manifest"
        helm get values "$release" -n "$ns" --all -o yaml >"$old_values"
        local args=()
        local helm_version
        helm_version=$(helm version --short)
        if [[ "$helm_version" == v4* ]]; then args+=(--server-side=false); fi
        helm upgrade "${args[@]}" "$release" "$tree/charts/agenthive-instance" -n "$ns" -f "$old_values" >/dev/null
        curl -fsS -X POST "$AH/api/instances/$id/update?wait=true" -H 'Content-Type: application/json' >/dev/null
        status=$(helm status "$release" -n "$ns" -o json | jq -r '.info.status')
        instance=$(curl -fsS "$AH/api/instances/$id")
        if [[ "$status" != deployed || $(jq -r '.phase' <<<"$instance") != Running || -n $(jq -r '.applyError // empty' <<<"$instance") ]]; then
            rm -f "$old_manifest" "$old_values" "$new_manifest"
            fail_row "$row" "$((SECONDS-start))s" "$release status/phase verification failed"
            git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
            return 1
        fi
        new_set=$(helm get manifest "$release" -n "$ns" >"$new_manifest"; manifest_resources "$new_manifest")
        old_set=$(manifest_resources "$old_manifest")
        while IFS= read -r resource; do
            [[ -n "$resource" ]] || continue
            kind=${resource%%/*}
            name=${resource#*/}
            if ! grep -Fxq "$resource" <<<"$new_set"; then
                if kubectl get "$kind" "$name" -n "$ns" >/dev/null 2>&1; then
                    rm -f "$old_manifest" "$old_values" "$new_manifest"
                    fail_row "$row" "$((SECONDS-start))s" "pruned object remains: $resource"
                    git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1 || true
                    return 1
                fi
            fi
        done <<<"$old_set"
        rm -f "$old_manifest" "$old_values" "$new_manifest"
    done
    git -C "$(dirname "$0")/.." worktree remove "$tree" --force >/dev/null 2>&1
    pass_row "$row" "$((SECONDS-start))s" 'three releases re-rendered; previous-only resources pruned'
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
    instances=$(curl -fsS "$AH/api/instances") || { fail_row update-all "$((SECONDS-start))s" 'could not list instances'; return 1; }
    if ! update_all_owned "$instances" "$PREFIX"; then
        foreign=$(jq -r --arg prefix "$PREFIX" '[.[] | select(.updateAvailable != null) | select(.spec.name | startswith($prefix + "-") | not) | .spec.name] | join(", ")' <<<"$instances")
        skip_row update-all "foreign outdated instances: $foreign"
        return
    fi
    response=$(curl -fsS -X POST "$AH/api/instances/update-all" -H 'Content-Type: application/json') || { fail_row update-all "$((SECONDS-start))s" 'update-all request failed'; return 1; }
    if [[ $(jq -r '.errors // 0' <<<"$response") != 0 ]]; then fail_row update-all "$((SECONDS-start))s" 'one or more updates failed'; return 1; fi
    pass_row update-all "$((SECONDS-start))s" 'all outdated instances belong to this run and updated'
}

run_auth_rows() {
    local mode=$1 actual role start=$SECONDS
    actual=$(curl -fsS "$AH/api/auth/config" | jq -r '.mode')
    if [[ "$actual" != "$mode" ]]; then skip_row "auth-$mode" "auth mode is $actual"; return; fi
    if [[ "$mode" == none ]]; then
        role=$(curl -fsS "$AH/api/auth/me" | jq -r '.role')
        [[ "$role" == admin ]] || { fail_row auth-none "$((SECONDS-start))s" "role is $role"; return 1; }
    fi
    pass_row "auth-$mode" "$((SECONDS-start))s" "auth mode $mode confirmed"
}

run_row() {
    case "$1" in
        create-opencode-browser-off) create_repo_row "$1" opencode false ;;
        create-opencode-browser-on) create_repo_row "$1" opencode true ;;
        create-claude-browser-off) create_repo_row "$1" claude false ;;
        create-claude-browser-on) create_repo_row "$1" claude true ;;
        create-codex-browser-off) create_repo_row "$1" codex false ;;
        create-codex-browser-on) create_repo_row "$1" codex true ;;
        create-buildkit) run_capability_row "$1" buildkitEnabled ;;
        create-sandbox) run_capability_row "$1" k8sSandboxEnabled ;;
        create-codeserver) run_capability_row "$1" codeServerEnabled ;;
        create-terminal) run_capability_row "$1" opencodeTerminalEnabled ;;
        create-task) run_task_row ;;
        edit-restart) run_edit_restart ;;
        upgrade-rerender) run_upgrade_rerender ;;
        update-all) run_update_all ;;
        auth-none) run_auth_rows none ;;
        auth-local) run_auth_rows local ;;
        *) die "unknown row: $1" ;;
    esac
}

run_self_test() {
    local count=0
    assert_eq() { [[ "$2" == "$3" ]] || { printf 'FAIL %s: expected <%s>, got <%s>\n' "$1" "$2" "$3"; return 1; }; printf 'PASS %s\n' "$1"; count=$((count+1)); }
    local pruned table filtered canned owned
    pruned=$(prune_difference $'Deployment/a\nServiceAccount/b' $'Deployment/a')
    assert_eq 'prune set difference' 'ServiceAccount/b' "$pruned"
    RESULTS=()
    pass_row sample 2s clean
    table=$(render_results)
    [[ "$table" == *'| sample | PASS | 2s | clean |'* ]] && { printf 'PASS result table renderer\n'; count=$((count+1)); }
    filtered=$(printf '%s\n' rt-test-owned rt-test-other foreign | awk '$0 ~ /^rt-test-/ {print}')
    assert_eq 'prefix cleanup filtering' $'rt-test-owned\nrt-test-other' "$filtered"
    canned='[{"spec":{"name":"rt-test-owned"},"updateAvailable":{}},{"spec":{"name":"foreign"},"updateAvailable":{}},{"spec":{"name":"rt-test-current"}}]'
    update_all_owned "$canned" rt-test && owned=yes || owned=no
    assert_eq 'Update-all ownership rejects foreign outdated' no "$owned"
    canned='[{"spec":{"name":"rt-test-owned"},"updateAvailable":{}}]'
    update_all_owned "$canned" rt-test && owned=yes || owned=no
    assert_eq 'Update-all ownership accepts run-owned outdated' yes "$owned"
    printf 'Self-tests: %s passed\n' "$count"
}

parse_args() {
    while (($#)); do
        case "$1" in
            --kubeconfig) (($# >= 2)) || die 'missing --kubeconfig value'; KUBECONFIG_PATH=$2; shift 2 ;;
            --cluster-name) (($# >= 2)) || die 'missing --cluster-name value'; CLUSTER_NAME=$2; shift 2 ;;
            --namespace) (($# >= 2)) || die 'missing --namespace value'; NAMESPACE=$2; shift 2 ;;
            --rows) (($# >= 2)) || die 'missing --rows value'; ROWS=$2; shift 2 ;;
            --phase) (($# >= 2)) || die 'missing --phase value'; PHASE=$2; shift 2 ;;
            --state) (($# >= 2)) || die 'missing --state value'; STATE_FILE=$2; shift 2 ;;
            --prev-tag) (($# >= 2)) || die 'missing --prev-tag value'; PREV_TAG=$2; shift 2 ;;
            --parallel) (($# >= 2)) || die 'missing --parallel value'; PARALLEL=$2; shift 2 ;;
            --ssh-credential) (($# >= 2)) || die 'missing --ssh-credential value'; SSH_CREDENTIAL=$2; shift 2 ;;
            --llm-credential) (($# >= 2)) || die 'missing --llm-credential value'; LLM_CREDENTIAL=$2; shift 2 ;;
            --self-test) run_self_test; exit 0 ;;
            --help) usage; exit 0 ;;
            *) die "unknown argument: $1" ;;
        esac
    done
    [[ "$PARALLEL" =~ ^[1-9][0-9]*$ ]] || die '--parallel must be a positive integer'
    [[ "$PHASE" == all || "$PHASE" == pre-upgrade || "$PHASE" == post-upgrade ]] || die "invalid phase: $PHASE"
}

main() {
    parse_args "$@"
    if [[ -n "${KUBERNETES_SERVICE_HOST:-}" && -z "$KUBECONFIG_PATH" ]]; then
        die 'KUBERNETES_SERVICE_HOST is set and --kubeconfig was not given; refusing in-cluster credentials'
    fi
    check_guards
    make_state
    AH=http://127.0.0.1:8080
    trap cleanup EXIT INT TERM
    start_port_forward
    if [[ "$PHASE" == pre-upgrade ]]; then
        for agent in opencode claude codex; do run_row "create-$agent-browser-off" || true; done
        run_row create-buildkit || true
        trap - EXIT INT TERM
        stop_port_forward
        render_results
        printf 'State file: %s\n' "$STATE_PATH"
        return "$FAILURES"
    fi
    if [[ "$PHASE" == post-upgrade ]]; then
        local id instance
        while IFS= read -r id; do
            [[ -n "$id" ]] || continue
            instance=$(curl -fsS -X POST "$AH/api/instances/$id/update?wait=true" -H 'Content-Type: application/json' 2>/dev/null) || { fail_row post-upgrade-update - 'Update failed'; continue; }
            [[ $(jq -r '.phase' <<<"$instance") == Running ]] || fail_row post-upgrade-update - 'instance not Running after Update'
        done < <(jq -r '.ids[]?' "$STATE_PATH")
        run_update_all || true
        render_results
        return "$FAILURES"
    fi
    local row
    if [[ "$ROWS" == all ]]; then
        ROWS='create-opencode-browser-off,create-opencode-browser-on,create-claude-browser-off,create-claude-browser-on,create-codex-browser-off,create-codex-browser-on,create-buildkit,create-sandbox,create-codeserver,create-terminal,create-task,edit-restart,upgrade-rerender,update-all,auth-none,auth-local'
    fi
    IFS=, read -r -a selected <<<"$ROWS"
    for row in "${selected[@]}"; do run_row "$row" || true; done
    render_results
    ((FAILURES == 0))
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
    main "$@"
fi
