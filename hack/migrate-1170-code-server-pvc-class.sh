#!/bin/sh
# One-time fix for #1170: before v0.9.4, the code-server IDE volume
# (<agent namespace>-code-server-data) ignored the fleet storage class and was
# created on the cluster's default class. A PVC's class can't be changed, so
# this script re-creates the claim on the agent's class. The IDE data on it
# (settings, extensions, home files) is lost.
#
# Usage:
#   AGENTHIVE_URL=https://agenthive.example.com AGENTHIVE_API_KEY=<admin key> \
#     hack/migrate-1170-code-server-pvc-class.sh            # dry run: list only
#   ... hack/migrate-1170-code-server-pvc-class.sh --apply  # act
#
# Environment:
#   AGENTHIVE_URL        AgentHive base URL (required)
#   AGENTHIVE_API_KEY    admin API key; leave empty only when sign-in is off
#   AGENTHIVE_NAMESPACE  namespace AgentHive runs in (default: agenthive)
#   KUBECONFIG           the cluster AgentHive runs on (kubectl's usual rules)
#
# Needs kubectl, curl and jq. Run it once after upgrading to v0.9.4; it can be
# deleted in a later release.
#
# For each agent with a non-empty storage class whose code-server PVC is on
# another class:
#   - code-server on, agent running: stop it, wait until no pod uses the PVC,
#     delete the PVC, start the agent, check the new PVC's class.
#   - code-server on, agent stopped (or a task-mode agent with no pod using
#     the PVC): delete the PVC, re-render the agent
#     (POST /api/instances/{id}/update, it stays stopped), check the new PVC.
#   - code-server off (the PVC is left over, AgentHive keeps capability PVCs):
#     delete the PVC. If the agent hasn't restarted since code-server was
#     turned off, its pod still mounts the PVC: restart it first. It's created on the right class when code-server is
#     turned on again.
# Agents with an empty storage class, no code-server PVC, or a PVC already on
# their class are skipped. The script stops at the first failure and says which
# agent is left in what state.
set -eu

apply=false
case "${1:-}" in
  --apply) apply=true ;;
  "") ;;
  *) echo "usage: $0 [--apply]" >&2; exit 2 ;;
esac
: "${AGENTHIVE_URL:?set AGENTHIVE_URL to the AgentHive base URL}"
AGENTHIVE_URL=${AGENTHIVE_URL%/}
AGENTHIVE_API_KEY=${AGENTHIVE_API_KEY:-}
AGENTHIVE_NAMESPACE=${AGENTHIVE_NAMESPACE:-agenthive}
for tool in kubectl curl jq; do
  command -v "$tool" >/dev/null 2>&1 || { echo "ERROR: $tool not found" >&2; exit 1; }
done

fail() { echo "ERROR: $*" >&2; exit 1; }

# api METHOD PATH: AgentHive API call; the key goes to curl on stdin, never argv.
api() {
  if [ -n "$AGENTHIVE_API_KEY" ]; then
    printf 'header = "Authorization: Bearer %s"\n' "$AGENTHIVE_API_KEY" |
      curl -K - --fail --silent --show-error -X "$1" "$AGENTHIVE_URL$2" -o /dev/null
  else
    curl --fail --silent --show-error -X "$1" "$AGENTHIVE_URL$2" -o /dev/null </dev/null
  fi
}

# api_get PATH: AgentHive API GET, prints the body.
api_get() {
  if [ -n "$AGENTHIVE_API_KEY" ]; then
    printf 'header = "Authorization: Bearer %s"\n' "$AGENTHIVE_API_KEY" |
      curl -K - --fail --silent --show-error "$AGENTHIVE_URL$1"
  else
    curl --fail --silent --show-error "$AGENTHIVE_URL$1" </dev/null
  fi
}
phase_is() { [ "$(api_get "/api/instances/$1" | jq -r '.phase // ""')" = "$2" ]; }

pvc_uid() { kubectl get pvc "$2" -n "$1" -o jsonpath='{.metadata.uid}' </dev/null 2>/dev/null || :; }
pvc_class() { kubectl get pvc "$2" -n "$1" -o jsonpath='{.spec.storageClassName}' </dev/null; }
pvc_exists() { kubectl get pvc "$2" -n "$1" >/dev/null 2>&1 </dev/null; }

# pods_using NS PVC: names of pods in NS that mount the claim.
pods_using() {
  kubectl get pods -n "$1" -o json </dev/null |
    jq -r --arg c "$2" '.items[] | select(any(.spec.volumes[]?; .persistentVolumeClaim.claimName == $c)) | .metadata.name'
}

# wait_until SECONDS CMD...: poll every 2s until CMD succeeds.
wait_until() {
  limit=$1; shift
  waited=0
  until "$@"; do
    [ "$waited" -lt "$limit" ] || return 1
    sleep 2; waited=$((waited + 2))
  done
}
no_pods_using() { [ -z "$(pods_using "$1" "$2")" ]; }
# old_pvc_gone NS PVC UID: the claim with that UID is gone. A render (the
# stop's own, or a reconcile) can re-create the claim under the same name
# right away; that new claim already gets the agent's class.
old_pvc_gone() { [ "$(pvc_uid "$1" "$2")" != "$3" ]; }
new_pvc_exists() { uid=$(pvc_uid "$1" "$2"); [ -n "$uid" ] && [ "$uid" != "$3" ]; }

agents=$(mktemp)
trap 'rm -f "$agents"' EXIT
kubectl get agentinstances -n "$AGENTHIVE_NAMESPACE" -o json </dev/null |
  jq -r '.items[] | select(.metadata.deletionTimestamp == null) | [
      .metadata.name,
      (.spec.name // ""),
      (.spec.namespace // ""),
      (.spec.storageClassName // ""),
      (if (.spec.capabilities // {}) | has("code-server") then "on" else "off" end),
      (if .spec.stopped == true or .spec.mode == "task" then "stopped" else "running" end)
    ] | @tsv' > "$agents"

found=0
tab=$(printf '\t')
while IFS="$tab" read -r id name ns class codeserver state; do
  [ -n "$id" ] && [ -n "$ns" ] && [ -n "$class" ] || continue
  pvc="$ns-code-server-data"
  pvc_exists "$ns" "$pvc" || continue
  current=$(pvc_class "$ns" "$pvc")
  [ "$current" != "$class" ] || continue
  found=$((found + 1))

  if [ "$codeserver" = off ]; then
    plan="code-server is off: delete the leftover PVC (restart first if a pod still mounts it)"
  elif [ "$state" = stopped ]; then
    plan="agent is stopped: delete the PVC, re-render (stays stopped)"
  else
    plan="agent is running: stop, delete the PVC, start"
  fi
  printf '%s (%s): %s is on class %s, agent class %s; %s\n' \
    "$name" "$id" "$pvc" "${current:-<cluster default>}" "$class" "$plan"
  [ "$apply" = true ] || continue

  case "$codeserver/$state" in
    off/*)
      if [ -n "$(pods_using "$ns" "$pvc")" ]; then
        # code-server was turned off but the agent hasn't restarted since:
        # its old pod still mounts the claim.
        api POST "/api/instances/$id/restart" || fail "$name: restart request failed; nothing changed"
        wait_until 600 no_pods_using "$ns" "$pvc" || fail "$name: restarted, but a pod still uses $pvc after 10 minutes; PVC unchanged"
        echo "  $name: restarted (its pod still mounted the IDE volume)"
      fi
      old=$(pvc_uid "$ns" "$pvc")
      kubectl delete pvc "$pvc" -n "$ns" --wait=false </dev/null >/dev/null || fail "$name: deleting $pvc failed; nothing changed"
      wait_until 300 old_pvc_gone "$ns" "$pvc" "$old" || fail "$name: $pvc still exists after 5 minutes (Terminating?); agent untouched"
      echo "  $name: leftover PVC deleted"
      ;;
    on/running)
      old=$(pvc_uid "$ns" "$pvc")
      api POST "/api/instances/$id/stop" || fail "$name: stop request failed; agent state unknown, PVC unchanged"
      wait_until 600 phase_is "$id" Stopped || fail "$name: not Stopped 10 minutes after the stop request; PVC unchanged"
      wait_until 600 no_pods_using "$ns" "$pvc" || fail "$name: agent STOPPED but a pod still uses $pvc after 10 minutes; PVC unchanged"
      kubectl delete pvc "$pvc" -n "$ns" --wait=false </dev/null >/dev/null || fail "$name: agent STOPPED, deleting $pvc failed; start it again from the UI"
      wait_until 300 old_pvc_gone "$ns" "$pvc" "$old" || fail "$name: agent STOPPED, $pvc still Terminating after 5 minutes"
      api POST "/api/instances/$id/start" || fail "$name: agent STOPPED, old PVC deleted, start request failed; start it from the UI"
      wait_until 600 new_pvc_exists "$ns" "$pvc" "$old" || fail "$name: agent started but $pvc was not re-created within 10 minutes"
      wait_until 600 phase_is "$id" Running || fail "$name: new $pvc exists but the agent is not Running after 10 minutes; check it in the UI"
      ;;
    on/stopped)
      [ -z "$(pods_using "$ns" "$pvc")" ] || fail "$name: agent is stopped but a pod still uses $pvc; nothing changed"
      old=$(pvc_uid "$ns" "$pvc")
      kubectl delete pvc "$pvc" -n "$ns" --wait=false </dev/null >/dev/null || fail "$name: deleting $pvc failed; nothing changed"
      wait_until 300 old_pvc_gone "$ns" "$pvc" "$old" || fail "$name: $pvc still Terminating after 5 minutes"
      if ! new_pvc_exists "$ns" "$pvc" "$old"; then
        api POST "/api/instances/$id/update" || fail "$name: PVC deleted, re-render request failed; agent still stopped, run Update or Start from the UI"
      fi
      wait_until 600 new_pvc_exists "$ns" "$pvc" "$old" || fail "$name: re-render did not re-create $pvc within 10 minutes; agent still stopped"
      ;;
  esac
  if [ "$codeserver" = on ]; then
    now=$(pvc_class "$ns" "$pvc")
    [ "$now" = "$class" ] || fail "$name: new $pvc is on class '${now:-<cluster default>}', expected '$class'"
    echo "  $name: $pvc re-created on class $now ($state)"
  fi
done < "$agents"

if [ "$found" -eq 0 ]; then
  echo "No agent needs changes."
elif [ "$apply" = false ]; then
  echo "Dry run: $found agent(s) listed. Run again with --apply to make these changes."
fi
