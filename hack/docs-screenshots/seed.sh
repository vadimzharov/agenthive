#!/usr/bin/env bash
# Seed a throwaway AgentHive install with the demo data the documentation
# screenshots show. Run it against a fresh install that nobody else uses:
# it adds users, credentials, repositories, skills and agents.
#
#   seed.sh none       # while the install runs with auth.mode=none
#   seed.sh local      # after switching the same install to auth.mode=local
#   seed.sh access     # AgentHive access parent and children, terminal tabs (auth.mode=local)
#   seed.sh templates  # personal & shared templates, orchestrator, agent from template (auth.mode=local)
#
# Environment:
#   AH_URL            AgentHive base URL, e.g. http://localhost:8090 (a port-forward)
#   AH_NAMESPACE      AgentHive's namespace (for the users Secret), default agenthive
#   KUBECTL           kubectl command, default "kubectl"
#   DEMO_PASSWORD     password for the demo users alice and bob (required for "local")
#   DEMO_REPO_URL     SSH URL of a real repository the deploy key below can read
#   DEMO_SSH_KEY      private key file for that repository (the .pub and a
#                     known_hosts file next to it: $DEMO_SSH_KEY.pub, $DEMO_SSH_KEY.known_hosts)
#   LLM_BASE_URL, LLM_MODEL, LLM_API_KEY
#                     an OpenAI-compatible gateway, so agents answer in screenshots.
#                     The capture script masks the URL.
#
# Everything else is fake: example.com hosts, made-up tokens and keys.
set -euo pipefail

AH_URL=${AH_URL:?set AH_URL}
AH_NAMESPACE=${AH_NAMESPACE:-agenthive}
KUBECTL=${KUBECTL:-kubectl}
STATE=${STATE_DIR:-$(mktemp -d)}
umask 077

# --- API helpers -----------------------------------------------------------
# login <user> <password>: stores the session cookie for later calls.
login() {
  local hdrs; hdrs=$(mktemp)
  jq -n --arg u "$1" --arg p "$2" '{username:$u,password:$p}' |
    curl -sf -o /dev/null -D "$hdrs" -X POST "$AH_URL/api/auth/login" \
      -H 'Content-Type: application/json' -d @-
  grep -i '^set-cookie: agenthive-session=' "$hdrs" | sed -E 's/^[Ss]et-[Cc]ookie: //; s/;.*//' | tr -d '\r' > "$STATE/$1.cookie"
  rm -f "$hdrs"
}
# api <user|-> <METHOD> <path> [json]: "-" means no session (auth.mode=none).
# A 409, or a 400 saying "already", counts as success, so the seed can be re-run.
api() {
  local who=$1 method=$2 path=$3 body=${4:-} cookie=() out code
  [ "$who" != "-" ] && cookie=(-H "Cookie: $(cat "$STATE/$who.cookie")")
  if [ -n "$body" ]; then
    out=$(curl -s -w '\n%{http_code}' -X "$method" "$AH_URL$path" "${cookie[@]}" -H 'Content-Type: application/json' -d "$body")
  else
    out=$(curl -s -w '\n%{http_code}' -X "$method" "$AH_URL$path" "${cookie[@]}")
  fi
  code=${out##*$'\n'}; out=${out%$'\n'*}
  case "$code" in
    2*|409) printf '%s\n' "$out" ;;
    400) case "$out" in *already*) printf '%s\n' "$out" ;; *) echo "$method $path -> HTTP $code: $out" >&2; return 1 ;; esac ;;
    *) echo "$method $path -> HTTP $code: $out" >&2; return 1 ;;
  esac
}
# cred_id <user> <name>: the caller's own credential first, else one shared with them.
cred_id() { api "$1" GET /api/credentials | jq -r --arg n "$2" --arg o "local:$1" '[.[] | select(.name==$n)] | (map(select(.owner==$o)) + .) | .[0].id // empty'; }
inst_id() { api "$1" GET /api/instances | jq -r --arg n "$2" '.[] | select(.spec.name==$n) | .spec.id'; }
wait_phase() { # wait_phase <user> <name> <phase...>
  local who=$1 name=$2; shift 2
  for _ in $(seq 1 90); do
    p=$(api "$who" GET /api/instances | jq -r --arg n "$name" '.[] | select(.spec.name==$n) | .phase')
    for want in "$@"; do [ "$p" = "$want" ] && { echo "$name: $p"; return 0; }; done
    sleep 5
  done
  echo "$name: still $p" >&2; return 1
}
fake_ssh_key() { # a throwaway key pair, never added to any git host
  local f="$STATE/fake-$1"; rm -f "$f" "$f.pub"
  ssh-keygen -q -t ed25519 -N '' -C "$1@example.com" -f "$f"
}
known_hosts_example='github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl'

# --- AgentHive access and terminal tabs (#463, #673) -------------------------
# alice's "orchestrator" gets the agenthive-access capability and creates two
# children with its own instance key, from inside its pod, the way a real
# agent would (the key never leaves the pod). A key can't create a protected
# child, so alice turns deletion protection on for one of them afterwards: the
# delete-parent dialog then shows a protected child. The orchestrator also
# gets a second terminal tab. Needs auth.mode=local and seed.sh local's users
# (it adds them if missing).
seed_access() {
  : "${DEMO_PASSWORD:?set DEMO_PASSWORD}"
  local admin_pw id pod child
  admin_pw=$($KUBECTL -n "$AH_NAMESPACE" get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d)
  login admin "$admin_pw"
  add_users
  login alice "$DEMO_PASSWORD"
  api alice POST /api/instances "$(jq -n '{name:"orchestrator", agentType:"claude",
      capabilities:{toolbox:{}, "agenthive-access":{maxChildren:3}}}')" >/dev/null
  wait_phase alice orchestrator Running
  id=$(inst_id alice orchestrator)
  pod=$($KUBECTL -n "hive-$id" get pods -o jsonpath='{.items[0].metadata.name}')
  for child in '{"name":"test-runner","agentType":"opencode","capabilities":{"toolbox":{}}}' \
               '{"name":"release-notes","agentType":"claude","capabilities":{"toolbox":{}}}'; do
    # shellcheck disable=SC2016 # expanded inside the agent's pod
    $KUBECTL -n "hive-$id" exec -i "$pod" -c agent -- sh -c 'curl -sS -o /dev/null -w "child: HTTP %{http_code}\n" \
      --cacert "$AGENTHIVE_CA_FILE" -H "Authorization: Bearer $(cat /etc/agenthive/access/api-key)" \
      -H "Content-Type: application/json" -X POST "$AGENTHIVE_URL/api/instances" -d @-' <<<"$child"
  done
  wait_phase alice test-runner Running
  wait_phase alice release-notes Running
  api alice PUT "/api/instances/$(inst_id alice release-notes)" '{"deletionProtection":true}' >/dev/null
  api alice POST "/api/instances/$id/sessions" '{"name":"review"}' >/dev/null
  access_used
}
# access_used: the orchestrator lists its children with its key, so the
# agent page shows a "last used" time (run it again after `capture.mjs access
# access-rotate`, which issues a new key and restarts the agent).
access_used() {
  local id pod
  login alice "$DEMO_PASSWORD"
  id=$(inst_id alice orchestrator)
  pod=$($KUBECTL -n "hive-$id" get pods -o jsonpath='{.items[0].metadata.name}')
  # shellcheck disable=SC2016 # expanded inside the agent's pod
  $KUBECTL -n "hive-$id" exec "$pod" -c agent -- sh -c 'curl -sS -o /dev/null -w "list children: HTTP %{http_code}\n" \
    --cacert "$AGENTHIVE_CA_FILE" -H "Authorization: Bearer $(cat /etc/agenthive/access/api-key)" \
    "$AGENTHIVE_URL/api/instances?parent=$AGENTHIVE_INSTANCE_ID"'
}

# --- auth.mode=none: an unowned agent and the privileged BuildKit warning ----
# Agents with tags for the tag filter and Agent page shots (auth.mode=none).
seed_tags() {
  local spec
  for spec in 'web-app:team:payments,experimental' 'payments-api:team:payments,env:prod' 'docs-writer:team:docs'; do
    api - POST /api/instances "$(jq -n --arg n "${spec%%:*}" --arg t "${spec#*:}" \
      '{name:$n, agentType:"opencode", tags:($t | split(",")), capabilities:{toolbox:{}, terminal:{}}}')" >/dev/null
  done
  for n in web-app payments-api docs-writer; do wait_phase - "$n" Running; done
}

seed_none() {
  # Privileged BuildKit isolation only while this agent is created, so its
  # page shows the red "buildkitd runs privileged" banner afterwards.
  api - PUT /api/capabilities/buildkit/fleet-settings '{"values":{"isolation":"privileged","userNamespace":false}}' >/dev/null
  api - POST /api/instances "$(jq -n '{name:"shared-builder", agentType:"opencode",
      capabilities:{toolbox:{}, terminal:{}, buildkit:{}}}')" >/dev/null
  wait_phase - shared-builder Running
  api - PUT /api/capabilities/buildkit/fleet-settings '{"values":{"isolation":"rootless","userNamespace":true}}' >/dev/null
}

# --- auth.mode=local: users, library items, agents -----------------------------
add_users() {
  local f="$STATE/htpasswd"
  $KUBECTL -n "$AH_NAMESPACE" get secret agenthive-local-users -o jsonpath='{.data.htpasswd}' | base64 -d > "$f"
  for u in alice bob; do
    grep -q "^$u:" "$f" || htpasswd -nbB "$u" "$DEMO_PASSWORD" | grep . >> "$f"
  done
  $KUBECTL -n "$AH_NAMESPACE" create secret generic agenthive-local-users \
    --from-file=htpasswd="$f" --dry-run=client -o yaml | $KUBECTL apply -f - >/dev/null
  rm -f "$f"
  sleep 5
}

seed_local() {
  : "${DEMO_PASSWORD:?set DEMO_PASSWORD}"
  local admin_pw
  admin_pw=$($KUBECTL -n "$AH_NAMESPACE" get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d)
  login admin "$admin_pw"
  add_users
  login alice "$DEMO_PASSWORD"
  login bob "$DEMO_PASSWORD"

  # Fleet settings (admin)
  api admin PUT /api/settings/domain '{"domain":"apps.example.com","exposeByDefault":true}' >/dev/null
  if [ -n "${LLM_BASE_URL:-}" ]; then
    api admin PUT /api/settings/llm-endpoints "$(jq -n --arg u "$LLM_BASE_URL" --arg m "${LLM_MODEL:-default}" \
      '[{name:"team-gateway", baseUrl:$u, models:[$m]}]')" >/dev/null
  fi
  api admin POST /api/custom-skills "$(jq -n '{name:"code-review", description:"Checklist for reviewing a pull request",
      body:"# Code review\n\nCheck that the change has tests, that errors are handled, and that the docs match.\n",
      showOnHive:true, hiveLabel:"REVIEW"}')" >/dev/null
  api admin POST /api/custom-skills "$(jq -n '{name:"release-notes", description:"How to write release notes for this team",
      body:"# Release notes\n\nOne line per user-visible change, newest first.\n"}')" >/dev/null

  # Permission sets for the Settings and create-dialog shots.
  api admin POST /api/settings/sandbox-permission-sets '{"name":"gateway-routes","description":"Publish apps with Gateway API routes","rules":[{"apiGroups":["gateway.networking.k8s.io"],"resources":["httproutes"],"verbs":["get","list","watch","create","update","patch","delete"]}]}' >/dev/null
  api admin POST /api/settings/sandbox-permission-sets '{"name":"debug-pods","description":"Debug pods with kubectl debug","rules":[{"apiGroups":[""],"resources":["pods/ephemeralcontainers"],"verbs":["patch","update"]}]}' >/dev/null

  # alice's library
  if [ -n "${DEMO_SSH_KEY:-}" ]; then
    api alice POST /api/credentials "$(jq -n --rawfile k "$DEMO_SSH_KEY" --rawfile p "$DEMO_SSH_KEY.pub" --rawfile h "$DEMO_SSH_KEY.known_hosts" \
      '{name:"github-deploy-key", kind:"ssh", sshPrivateKey:$k, sshPublicKey:$p, sshKnownHosts:$h}')" >/dev/null
  else
    fake_ssh_key github-deploy-key
    api alice POST /api/credentials "$(jq -n --rawfile k "$STATE/fake-github-deploy-key" --rawfile p "$STATE/fake-github-deploy-key.pub" --arg h "$known_hosts_example" \
      '{name:"github-deploy-key", kind:"ssh", sshPrivateKey:$k, sshPublicKey:$p, sshKnownHosts:$h}')" >/dev/null
  fi
  # A fake key when LLM_API_KEY isn't set: the create-dialog shots select this credential.
  api alice POST /api/credentials "$(jq -n --arg k "${LLM_API_KEY:-example-not-a-real-key}" '{name:"llm-gateway-key", kind:"env", envValues:{LLM_API_KEY:$k}}')" >/dev/null
  api alice POST /api/credentials '{"name":"github-cli","kind":"env","envValues":{"GH_TOKEN":"ghp_exampleexampleexampleexample0000"}}' >/dev/null
  api alice POST /api/credentials '{"name":"old-api-key","kind":"env","envValues":{"EXAMPLE_API_KEY":"not-a-real-key"}}' >/dev/null
  api alice POST /api/credentials "$(jq -n --arg c "$(printf 'apiVersion: v1\nkind: Config\nclusters:\n- name: staging\n  cluster:\n    server: https://k8s.staging.example.com\n')" \
    '{name:"staging-kubeconfig", kind:"file", fileName:"kubeconfig", contentBase64:($c|@base64), envVar:"KUBECONFIG", description:"Read-only access to the staging cluster"}')" >/dev/null
  api alice POST /api/credentials '{"name":"registry-example","kind":"registry","registryServer":"registry.example.com","registryUsername":"alice","registryPassword":"not-a-real-password"}' >/dev/null
  api alice POST /api/repositories "$(jq -n --arg u "${DEMO_REPO_URL:-git@github.com:example-org/web-app.git}" '{url:$u, name:"web-app", defaultRef:"main"}')" >/dev/null
  api alice POST /api/repositories '{"url":"git@github.com:example-org/infra.git","name":"infra","defaultRef":"main"}' >/dev/null
  api alice POST /api/repositories '{"url":"git@github.com:example-org/docs-site.git","name":"docs-site","defaultRef":"main"}' >/dev/null

  # Shared items: only admins can share (their own or unowned items).
  api admin POST /api/credentials '{"name":"team-npm-token","kind":"env","envValues":{"NPM_TOKEN":"npm_exampleexampleexample"}}' >/dev/null
  api admin PUT "/api/credentials/$(cred_id admin team-npm-token)/shared" '{"shared":true}' >/dev/null
  api admin POST /api/repositories '{"url":"git@github.com:example-org/design-system.git","name":"design-system","defaultRef":"main"}' >/dev/null
  api admin PUT "/api/repositories/$(api admin GET /api/repositories | jq -r '.[]|select(.name=="design-system")|.id')/shared" '{"shared":true}' >/dev/null
  # bob's own library
  api bob POST /api/credentials '{"name":"bob-api-token","kind":"env","envValues":{"OPENAI_API_KEY":"sk-example-not-a-real-key"}}' >/dev/null

  # alice's agents
  local ssh gw npm old
  ssh=$(cred_id alice github-deploy-key); gw=$(cred_id alice llm-gateway-key); npm=$(cred_id alice team-npm-token); old=$(cred_id alice old-api-key)
  local llm='{}'
  [ -n "${LLM_BASE_URL:-}" ] && llm=$(jq -n --arg u "$LLM_BASE_URL" --arg m "${LLM_MODEL:-default}" '{llmBaseUrl:$u, llmModels:[$m], llmSetDefault:true}')
  local envs; envs=$(jq -n --arg a "$gw" --arg b "$npm" '[$a,$b] | map(select(. != ""))')
  api alice POST /api/instances "$(jq -n --argjson llm "$llm" --argjson envs "$envs" --arg ssh "$ssh" --arg repo "${DEMO_REPO_URL:-}" '
      {name:"web-app", agentType:"opencode", customSkills:["code-review"],
       capabilities:{toolbox:{}, terminal:{}, browser:{}},
       sshCredentialId:$ssh, envCredentialIds:$envs,
       env:[{name:"LOG_LEVEL", value:"debug"}]}
      + (if $repo != "" then {repos:[{url:$repo, ref:"main"}]} else {} end) + $llm')" >/dev/null
  api alice POST /api/instances "$(jq -n --arg old "$old" '{name:"docs-writer", agentType:"claude",
      capabilities:{toolbox:{}, terminal:{}}, envCredentialIds:(if $old == "" then [] else [$old] end), customSkills:["release-notes"]}')" >/dev/null
  api alice POST /api/instances "$(jq -n --argjson llm "$llm" --argjson envs "$envs" --arg ssh "$ssh" --arg repo "${DEMO_REPO_URL:-}" '
      {name:"nightly-tests", agentType:"opencode", mode:"task",
       taskInstructions:"The repository is cloned in /workspace. List its top-level folders and say in one sentence what each one is for.",
       capabilities:{toolbox:{}}, sshCredentialId:$ssh, envCredentialIds:$envs}
      + (if $repo != "" then {repos:[{url:$repo, ref:"main"}]} else {} end) + $llm')" >/dev/null

  # bob's agent
  api bob POST /api/instances '{"name":"bob-reviewer","agentType":"codex","capabilities":{"toolbox":{},"terminal":{}}}' >/dev/null

  wait_phase alice web-app Running
  wait_phase alice docs-writer Running
  wait_phase bob bob-reviewer Running
  wait_phase alice nightly-tests Succeeded Failed

  # Save web-app's config so the saved-config pages have an entry.
  api alice POST "/api/instances/$(inst_id alice web-app)/save-config" '{"name":"web-app-opencode"}' >/dev/null || true
  echo "seeded; session cookies in $STATE"
}

# Steps the capture script runs between shots ------------------------------------
# unshare: the admin stops sharing team-npm-token (alice's web-app keeps it attached)
unshare() {
  local admin_pw; admin_pw=$($KUBECTL -n "$AH_NAMESPACE" get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d)
  login admin "$admin_pw"; api admin PUT "/api/credentials/$(cred_id admin team-npm-token)/shared" '{"shared":false}' >/dev/null
}
# delete-old-key: remove old-api-key behind AgentHive's back, as the docs describe
delete_old_key() {
  local admin_pw id; admin_pw=$($KUBECTL -n "$AH_NAMESPACE" get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d)
  login admin "$admin_pw"; id=$(cred_id admin old-api-key)
  $KUBECTL -n "$AH_NAMESPACE" delete configmap "credential-$id" secret "credential-$id" --ignore-not-found >/dev/null
}
# edit-skill: change code-review so web-app shows Skills outdated
edit_skill() {
  local admin_pw; admin_pw=$($KUBECTL -n "$AH_NAMESPACE" get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d)
  login admin "$admin_pw"
  api admin PUT /api/custom-skills/code-review "$(jq -n '{description:"Checklist for reviewing a pull request",
      body:"# Code review\n\nCheck that the change has tests, that errors are handled, that the docs match,\nand that no secrets or internal hostnames are in the diff.\n", showOnHive:true, hiveLabel:"REVIEW"}')" >/dev/null
}

# call <user> <METHOD> <path> [json]: one API call as a demo user (logs in first).
call() {
  local who=$1; shift
  if [ "$who" = admin ]; then login admin "$($KUBECTL -n "$AH_NAMESPACE" get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d)"
  elif [ "$who" != "-" ]; then login "$who" "$DEMO_PASSWORD"; fi
  api "$who" "$@"
}
# restart <user> <agent>: restart an agent and wait until it's Running again.
restart_agent() {
  local id; id=$(call "$1" GET /api/instances | jq -r --arg n "$2" '.[] | select(.spec.name==$n) | .spec.id')
  api "$1" POST "/api/instances/$id/restart" >/dev/null
  sleep 10; wait_phase "$1" "$2" Running
}

# queue-tasks: on web-app, one long task running, two queued, the last cancelled.
queue_tasks() {
  login alice "$DEMO_PASSWORD"
  local id t3; id=$(inst_id alice web-app)
  api alice POST "/api/instances/$id/tasks" '{"instructions":"Run the shell command `sleep 150`, then list the Go packages under /workspace/internal in one line."}' >/dev/null
  sleep 5
  api alice POST "/api/instances/$id/tasks" '{"instructions":"Summarize the last five commits in /workspace in three bullets."}' >/dev/null
  t3=$(api alice POST "/api/instances/$id/tasks" '{"instructions":"Update the Go dependencies and run the tests."}' | jq -r '.id // .taskId')
  sleep 2
  api alice DELETE "/api/instances/$id/tasks/$t3" >/dev/null
}

# retain-agent: a small agent with volume retention Retain, for the delete dialog.
retain_agent() {
  login alice "$DEMO_PASSWORD"
  api alice POST /api/instances '{"name":"scratch-pad","agentType":"opencode","volumeRetentionPolicy":"retain","capabilities":{"toolbox":{},"terminal":{}}}' >/dev/null
  wait_phase alice scratch-pad Running
}

# --- Agent Templates (#916) ---------------------------------------------------
# Creates templates and related agents for the Templates page screenshots.
# Needs auth.mode=local and seed.sh local's users.
seed_templates() {
  : "${DEMO_PASSWORD:?set DEMO_PASSWORD}"
  local admin_pw go_fixer_id image_builder_id

  admin_pw=$($KUBECTL -n "$AH_NAMESPACE" get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d)
  login admin "$admin_pw"
  add_users
  login alice "$DEMO_PASSWORD"

  # 1. Personal template: go-fixer (opencode, toolbox + terminal, open repos with allowed list, open tags)
  local ssh_id; ssh_id=$(cred_id alice github-deploy-key)
  api alice POST /api/templates "$(jq -n --arg repo "${DEMO_REPO_URL:-git@github.com:example-org/web-app.git}" --arg ssh "$ssh_id" '{
    name: "go-fixer",
    description: "Fix Go code in a repository",
    instance: {
      agentType: "opencode",
      capabilities: { toolbox: {}, terminal: {} },
      sshCredentialId: $ssh
    },
    parameters: [
      { field: "repos", allowed: [{ url: $repo, branch: "main" }] },
      { field: "tags" }
    ]
  }')" >/dev/null

  # 2. Shared template: image-builder (codex, toolbox + buildkit, no open fields)
  api admin POST /api/templates "$(jq -n '{
    name: "image-builder",
    shared: true,
    description: "Build container images with BuildKit",
    instance: {
      agentType: "codex",
      capabilities: { toolbox: {}, buildkit: {} }
    }
  }')" >/dev/null

  # 3. Orchestrator with agenthive-access limited to go-fixer
  go_fixer_id=$(api alice GET /api/templates | jq -r '.[] | select(.name=="go-fixer") | .id')
  api alice POST /api/instances "$(jq -n --arg tpl "$go_fixer_id" '{
    name: "pr-orchestrator",
    agentType: "claude",
    capabilities: {
      toolbox: {},
      "agenthive-access": {
        maxChildren: 3,
        children: { source: "templates", templates: [$tpl] }
      }
    }
  }')" >/dev/null
  wait_phase alice pr-orchestrator Running

  # 4. Agent created from go-fixer template
  api alice POST /api/instances "$(jq -n --arg tpl "$go_fixer_id" --arg repo "${DEMO_REPO_URL:-git@github.com:example-org/web-app.git}" '{
    name: "go-fixer-demo",
    templateId: $tpl,
    parameters: {
      repos: [{ url: $repo }],
      tags: ["team:backend"]
    }
  }')" >/dev/null
  wait_phase alice go-fixer-demo Running
}

case "${1:-}" in
  call) shift; call "$@" ;;
  retain-agent) retain_agent ;;
  queue-tasks) queue_tasks ;;
  restart) restart_agent "$2" "$3" ;;
  none) seed_none ;;
  tags) seed_tags ;;
  local) seed_local ;;
  access) seed_access ;;
  access-used) access_used ;;
  unshare) unshare ;;
  delete-old-key) delete_old_key ;;
  edit-skill) edit_skill ;;
  templates) seed_templates ;;
  *) echo "usage: $0 none|tags|local|unshare|delete-old-key|edit-skill|templates|call <user> <METHOD> <path> [json]|restart <user> <agent>" >&2; exit 2 ;;
esac
