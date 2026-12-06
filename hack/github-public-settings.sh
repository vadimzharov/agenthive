#!/usr/bin/env bash
# Apply the GitHub repository settings required before and after making the
# repository public. Run once before the visibility switch and once after it.
# The authenticated user must be a repository administrator for a real run.
#
# Usage: hack/github-public-settings.sh [--dry-run] [--repo owner/name]
#   --dry-run  Print every API call; perform GET requests only.
#   --repo     Repository to configure (default: vadimzharov/agenthive).
#   --help     Show this help.
set -euo pipefail

repo='vadimzharov/agenthive'
dry_run=false
while (($#)); do
  case "$1" in
    --dry-run) dry_run=true ;;
    --repo)
      (($# >= 2)) || { echo "--repo requires owner/name" >&2; exit 2; }
      repo=$2
      shift
      ;;
    --help|-h)
      sed -n '2,9p' "$0"
      exit 0
      ;;
    *) echo "Unknown argument: $1" >&2; exit 2 ;;
  esac
  shift
done
[[ $repo =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || {
  echo "Invalid repository (expected owner/name): $repo" >&2
  exit 2
}
owner=${repo%%/*}
name=${repo#*/}
base="repos/$owner/$name"
failures=0
skips=0
repo_private=true

helpful_refusal="Refusing to apply settings: authenticated user is not an administrator of $repo. Re-run as a repository admin or use --dry-run."

print_call() {
  local method=$1 endpoint=$2 body=${3-}
  printf '%s %s' "$method" "$endpoint"
  [[ -n $body ]] && printf ' %s' "$(jq -c . <<<"$body")"
  printf '\n'
}

# api_call stores the response body in API_BODY and status code in API_STATUS.
# On error, API_ERROR contains GitHub's message (or gh's diagnostic).
api_call() {
  local method=$1 endpoint=$2 body=${3-} response status
  API_BODY=''
  API_STATUS=''
  API_ERROR=''
  print_call "$method" "$endpoint" "$body"

  if [[ $dry_run == true && $method != GET ]]; then
    API_STATUS=DRY_RUN
    return 0
  fi

  local args=(api --include -X "$method" "$endpoint")
  [[ -n $body ]] && args+=(--input -)
  if [[ -n $body ]]; then
    response=$(printf '%s' "$body" | gh "${args[@]}" 2>&1) || true
  else
    response=$(gh "${args[@]}" 2>&1) || true
  fi
  status=$(sed -nE 's/^HTTP\/[0-9.]+ ([0-9]{3}).*/\1/p' <<<"$response" | tail -1)
  API_STATUS=${status:-000}
  if [[ $API_STATUS =~ ^2[0-9][0-9]$ || $API_STATUS == 303 ]]; then
    API_BODY=$(sed '1,/^[[:space:]]*\r\{0,1\}$/d' <<<"$response" | sed '/^HTTP\//d' | sed '/^[A-Za-z-]*: /d' | sed '/^[[:space:]]*$/d')
    return 0
  fi
  API_ERROR=$(jq -r '.message // empty' <<<"$response" 2>/dev/null || true)
  [[ -n $API_ERROR ]] || API_ERROR=$(tail -1 <<<"$response")
  [[ -n $API_ERROR ]] || API_ERROR="HTTP $API_STATUS"
  return 1
}

result_ok() { printf 'OK: %s\n' "$1"; }
result_skip() { printf 'SKIP (private): %s\n' "$1"; skips=$((skips + 1)); }
result_fail() { printf 'FAIL: %s: %s\n' "$1" "$2"; failures=$((failures + 1)); }

# A "not available" answer only counts as a skip while the repository is still
# private; after the switch the same answer is a real failure.
is_private_unavailable() {
  local status=$1 message=${2,,}
  [[ $repo_private == true ]] &&
  [[ $status == 403 || $status == 404 || $status == 422 ]] &&
    [[ $message == *private* || $message == *public*repository* ||
       $message == *advanced*security* || $message == *secret*scanning*not*available* ]]
}

write_setting() {
  local label=$1 method=$2 endpoint=$3 body=$4
  if api_call "$method" "$endpoint" "$body"; then
    if [[ $API_STATUS == DRY_RUN ]]; then
      printf 'OK (dry-run): %s\n' "$label"
    else
      result_ok "$label"
    fi
  elif is_private_unavailable "$API_STATUS" "$API_ERROR"; then
    result_skip "$label (not available yet while $repo is private): $API_ERROR"
  else
    result_fail "$label" "$API_ERROR (HTTP $API_STATUS)"
  fi
}

ruleset_body() {
  local ruleset_name=$1 target=$2 include_json=$3 rules_json=$4
  jq -cn --arg name "$ruleset_name" --arg target "$target" \
    --argjson include "$include_json" --argjson rules "$rules_json" \
    '{name:$name,target:$target,enforcement:"active",
      conditions:{ref_name:{include:$include,exclude:[]}},
      bypass_actors:[{actor_id:5,actor_type:"RepositoryRole",bypass_mode:"always"}],rules:$rules}'
}

apply_ruleset() {
  local label=$1 ruleset_name=$2 target=$3 include_json=$4 rules_json=$5
  local list id endpoint body
  if ! api_call GET "$base/rulesets"; then
    if is_private_unavailable "$API_STATUS" "$API_ERROR"; then result_skip "$label (not available yet while $repo is private): $API_ERROR"; else result_fail "$label" "$API_ERROR (HTTP $API_STATUS)"; fi
    return
  fi
  list=$API_BODY
  id=$(jq -r --arg n "$ruleset_name" '[.[] | select(.name == $n) | .id][0] // empty' <<<"$list")
  body=$(ruleset_body "$ruleset_name" "$target" "$include_json" "$rules_json")
  if [[ -n $id ]]; then endpoint="$base/rulesets/$id"; else endpoint="$base/rulesets"; fi
  if [[ -n $id ]]; then
    write_setting "$label" PUT "$endpoint" "$body"
  else
    write_setting "$label" POST "$endpoint" "$body"
  fi
}

environment_policies() {
  local endpoint="$base/environments/github-pages" policies_endpoint="$base/environments/github-pages/deployment-branch-policies"
  local body='{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}'
  local policies wanted_type wanted_name current failures_before=$failures

  if ! api_call GET "$endpoint"; then
    if is_private_unavailable "$API_STATUS" "$API_ERROR"; then result_skip "github-pages environment (not available yet while $repo is private): $API_ERROR"; else result_fail 'github-pages environment' "$API_ERROR (HTTP $API_STATUS)"; fi
    return
  fi
  printf 'Current github-pages environment policy: %s\n' "$(jq -c '.deployment_branch_policy // null' <<<"$API_BODY")"

  if [[ $dry_run == false ]]; then
    if ! api_call PUT "$endpoint" "$body"; then
      if is_private_unavailable "$API_STATUS" "$API_ERROR"; then result_skip "github-pages environment (not available yet while $repo is private): $API_ERROR"; else result_fail 'github-pages environment' "$API_ERROR (HTTP $API_STATUS)"; fi
      return
    fi
  else
    print_call PUT "$endpoint" "$body"
  fi

  if ! api_call GET "$policies_endpoint"; then
    if is_private_unavailable "$API_STATUS" "$API_ERROR"; then result_skip "github-pages deployment policies (not available yet while $repo is private): $API_ERROR"; else result_fail 'github-pages deployment policies' "$API_ERROR (HTTP $API_STATUS)"; fi
    return
  fi
  policies=$API_BODY
  printf 'Current github-pages deployment policies: %s\n' "$(jq -c '[.branch_policies[]? | {type,name}]' <<<"$policies")"

  for wanted_type in branch tag; do
    if [[ $wanted_type == branch ]]; then wanted_name=main; else wanted_name='v*'; fi
    current=$(jq -r --arg n "$wanted_name" --arg t "$wanted_type" '.branch_policies[]? | select(.name == $n and .type == $t) | .name' <<<"$policies")
    if [[ $current == "$wanted_name" ]]; then
      printf 'Policy already present: %s %s\n' "$wanted_type" "$wanted_name"
      continue
    fi
    body=$(jq -cn --arg type "$wanted_type" --arg name "$wanted_name" '{type:$type,name:$name}')
    write_setting "github-pages $wanted_type policy $wanted_name" POST "$policies_endpoint" "$body"
  done
  if ((failures == failures_before)); then
    if [[ $dry_run == true ]]; then
      printf 'OK (dry-run): github-pages custom deployment branch/tag policies\n'
    else
      result_ok 'github-pages custom deployment branch/tag policies'
    fi
  fi
}

echo "Target repository: $repo"
admin=false
if api_call GET "$base"; then
  admin=$(jq -r '.permissions.admin // false' <<<"$API_BODY")
  repo_private=$(jq -r '.private // false' <<<"$API_BODY")
  echo "Repository is $([[ $repo_private == true ]] && echo private || echo public)."
else
  result_fail 'repository admin check' "$API_ERROR (HTTP $API_STATUS)"
  echo "Summary: $failures failure(s), $skips skipped (private)."
  exit 1
fi
if [[ $admin != true && $dry_run == false ]]; then
  echo "$helpful_refusal" >&2
  exit 1
fi
if [[ $admin != true ]]; then
  echo "Non-admin dry-run: writes will only be printed."
fi

main_rules='[{"type":"pull_request","parameters":{"allowed_merge_methods":["merge","squash","rebase"],"dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,"require_last_push_approval":false,"required_approving_review_count":0,"required_review_thread_resolution":false}},{"type":"non_fast_forward"},{"type":"deletion"}]'
tag_rules='[{"type":"non_fast_forward"},{"type":"deletion"}]'
apply_ruleset 'main ruleset' main branch '["~DEFAULT_BRANCH"]' "$main_rules"
apply_ruleset 'release tags ruleset' 'release tags' tag '["refs/tags/v*","refs/tags/agent-tools-v*","refs/tags/browser-v*"]' "$tag_rules"

write_setting 'Actions fork PR approval (all outside collaborators)' PUT \
  "$base/actions/permissions/fork-pr-contributor-approval" \
  '{"approval_policy":"all_external_contributors"}'
write_setting 'Actions default workflow token permissions (read only; cannot approve PRs)' PUT \
  "$base/actions/permissions/workflow" \
  '{"default_workflow_permissions":"read","can_approve_pull_request_reviews":false}'
write_setting 'private vulnerability reporting (D6)' PUT "$base/private-vulnerability-reporting" '{}'
write_setting 'Dependabot alerts' PUT "$base/vulnerability-alerts" '{}'
write_setting 'Dependabot security updates' PUT "$base/automated-security-fixes" '{}'
write_setting 'secret scanning and push protection' PATCH "$base" \
  '{"security_and_analysis":{"secret_scanning":{"status":"enabled"},"secret_scanning_push_protection":{"status":"enabled"}}}'
environment_policies

echo "Summary: $failures failure(s), $skips skipped (private)."
((failures == 0))
