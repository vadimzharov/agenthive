#!/bin/sh
# One-time cleanup for code-server claims created before capability PVCs
# inherited the agent storage class. Requires kubectl, curl, jq.
set -eu

apply=false
if [ "${1:-}" = "--apply" ]; then apply=true; shift; fi
if [ "$#" -ne 0 ]; then echo "usage: $0 [--apply]" >&2; exit 2; fi
: "${AGENTHIVE_URL:?set AGENTHIVE_URL to the AgentHive base URL}"
: "${AGENTHIVE_API_KEY:?set AGENTHIVE_API_KEY to an admin API key}"
: "${AGENTHIVE_NAMESPACE:=agenthive}"

fail() { echo "ERROR: $*" >&2; exit 1; }
api() { curl --fail --silent --show-error -H "Authorization: Bearer $AGENTHIVE_API_KEY" -H 'Content-Type: application/json' "$@"; }
wait_gone() {
  ns=$1 name=$2
  i=0
  while kubectl get pvc "$name" -n "$ns" >/dev/null 2>&1; do
    i=$((i + 1)); [ "$i" -lt 120 ] || return 1
    sleep 2
  done
}

kubectl get agentinstances -n "$AGENTHIVE_NAMESPACE" -o json | jq -r '.items[] | [.metadata.name, .spec.storageClassName // "", ((.spec.capabilities["code-server"] // false) | tostring)] | @tsv' |
while IFS="$(printf '\t')" read -r id class enabled; do
  [ -n "$id" ] || continue
  ns="hive-$id"; pvc="$ns-code-server-data"
  [ -n "$class" ] || continue
  if ! kubectl get pvc "$pvc" -n "$ns" >/dev/null 2>&1; then continue; fi
  current=$(kubectl get pvc "$pvc" -n "$ns" -o jsonpath='{.spec.storageClassName}')
  [ "$current" = "$class" ] && continue
  if [ "$enabled" = "true" ]; then action="recreate claim (agent was $([ "$(kubectl get agentinstance "$id" -n "$AGENTHIVE_NAMESPACE" -o jsonpath='{.status.phase}')" = stopped ] && echo stopped || echo running))"; else action="delete leftover claim; leave agent stopped state unchanged"; fi
  printf '%s: current class=%s desired class=%s; %s\n' "$id" "${current:-<default>}" "$class" "$action"
  [ "$apply" = true ] || continue
  if [ "$enabled" = "true" ]; then
    was_stopped=$(kubectl get agentinstance "$id" -n "$AGENTHIVE_NAMESPACE" -o jsonpath='{.status.phase}')
    api -X POST "$AGENTHIVE_URL/api/instances/$id/stop" >/dev/null || fail "$id: stop failed; agent state unknown, PVC unchanged"
    i=0; while kubectl get pods -n "$ns" -o name | grep -q .; do i=$((i + 1)); [ "$i" -lt 120 ] || fail "$id: stop timed out; agent may be stopping, PVC unchanged"; sleep 2; done
    kubectl delete pvc "$pvc" -n "$ns" --wait=false >/dev/null || fail "$id: stopped, PVC deletion failed"
    wait_gone "$ns" "$pvc" || fail "$id: stopped, PVC deletion timed out"
    if [ "$was_stopped" = stopped ]; then
      api -X POST "$AGENTHIVE_URL/api/instances/$id/update" >/dev/null || fail "$id: PVC deleted; unchanged-spec update failed, agent remains stopped"
    else
      api -X POST "$AGENTHIVE_URL/api/instances/$id/start" >/dev/null || fail "$id: PVC deleted; start failed, agent remains stopped"
    fi
    i=0; while ! kubectl get pvc "$pvc" -n "$ns" >/dev/null 2>&1; do i=$((i + 1)); [ "$i" -lt 120 ] || fail "$id: render did not recreate PVC; agent may be running"
      sleep 2
    done
    current=$(kubectl get pvc "$pvc" -n "$ns" -o jsonpath='{.spec.storageClassName}')
    [ "$current" = "$class" ] || fail "$id: new PVC class '$current' differs from '$class'; agent may be running"
    if [ "$was_stopped" = stopped ]; then api -X POST "$AGENTHIVE_URL/api/instances/$id/stop" >/dev/null || fail "$id: new PVC verified; failed to restore stopped state"; fi
  else
    kubectl delete pvc "$pvc" -n "$ns" --wait=true || fail "$id: code-server off; leftover PVC deletion failed"
  fi
done
