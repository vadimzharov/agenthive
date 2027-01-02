# Documentation screenshots

`seed.sh` fills a throwaway AgentHive install with demo data, and
`capture.mjs` takes the screenshots in `docs/images/` from it with
Playwright (from `web/node_modules`; run `npm ci` in `web/` first). Shots use a
1440×900 viewport in the app's dark theme; the Webhooks editor is captured as a
wide full-page image to preserve its existing crop. Before each shot the page
is masked (the gateway URL, the demo repository and anything in `MASK`), and a
shot is refused if the page still matches `FORBID`.

Use a cluster nobody else uses: the procedure creates users, agents and
fleet settings, and edits and deletes some of them.

## What you need

- A fresh AgentHive install of the release you document, reached through a
  port-forward, for example on `localhost:8090`. Install it with
  `auth.mode=none` first; step 3 switches it to `local`.
- `kubectl` pointing at that cluster, `jq`, `curl`, `htpasswd`, `ssh-keygen`.
- Optional, so agents answer instead of failing: an OpenAI-compatible LLM
  gateway (`LLM_BASE_URL`, `LLM_MODEL`, `LLM_API_KEY`) and a repository with
  a deploy key (`DEMO_REPO_URL`, `DEMO_SSH_KEY` plus `.pub` and
  `.known_hosts` next to it). Without them the seed uses fake values.
- A browser: Playwright launches its own Chromium, or set `BROWSER_CDP_URL`
  to drive an existing one over the Chrome DevTools Protocol (CDP).

```sh
export AH_URL=http://localhost:8090 AH_NAMESPACE=agenthive-demo
export KUBECTL=kubectl STATE_DIR=$(mktemp -d) DEMO_PASSWORD=$(openssl rand -hex 12)
export DEMO_REPO_URL=... DEMO_SSH_KEY=... LLM_BASE_URL=... LLM_MODEL=... LLM_API_KEY=...
export MASK='node-name-1=node-1'                     # real value=shown value, comma-separated
export FORBID='internal\.example|registry\.internal'  # your real domains, registries, IPs
```

## Steps

```sh
S=hack/docs-screenshots
$S/seed.sh none                  # 1. unowned agent, privileged BuildKit banner
node $S/capture.mjs none         # 2. 10-none-mode is retaken at the end, see 9
$S/seed.sh tags                  #    three tagged agents; the tags phase also shoots the
node $S/capture.mjs tags         #    Network page Ingress card (puts the setting back)

helm upgrade agenthive ... -n $AH_NAMESPACE --reuse-values --set auth.mode=local
export ADMIN_PASSWORD=$($KUBECTL -n $AH_NAMESPACE get secret agenthive-initial-admin -o jsonpath='{.data.password}' | base64 -d)
$S/seed.sh local                 # 3. users alice and bob, credentials, repositories, skills, agents
node $S/capture.mjs local        # 4. pages, all eight Settings groups, the create dialog, agent page, Harness
node $S/capture.mjs local new-env-bundle settings-defaults api-keys harness-agents harness-image-override agents-tag-filter
node $S/capture.mjs webhooks     # Webhooks list and editor with demo-only data
node $S/capture.mjs images       # Images recipes and editor (auth.mode=local)

$S/seed.sh queue-tasks           # 5. a long task running on web-app, one queued, one cancelled
node $S/capture.mjs tasks        #    within the long task's 150 seconds
$S/seed.sh retain-agent          #    then wait until web-app's tasks have finished
node $S/capture.mjs tasks-done

$S/seed.sh unshare && node $S/capture.mjs unshared               # 6.
$S/seed.sh delete-old-key && node $S/capture.mjs deleted
$S/seed.sh edit-skill && node $S/capture.mjs skill-edited

$S/seed.sh access && node $S/capture.mjs access               # 7. AgentHive access and terminal tabs
$S/seed.sh access-used                                          #    after access-rotate, for "last used"
node $S/capture.mjs access access-agent-card

$S/seed.sh templates && node $S/capture.mjs templates           # 8. Agent Templates

helm upgrade ... --reuse-values --set auth.mode=none             # 9. back to none mode
node $S/capture.mjs none 10-none-mode                            # 10.

# Egress proxy, separate from the steps above: auth.mode=none, the Helm value
# egressProxy.enabled=true, the proxy set to Default, and an agent web-app on it
node $S/capture.mjs proxy
```

`node capture.mjs <phase> <shot> ...` retakes single shots. `seed.sh call
<user> <METHOD> <path> [json]` makes one API call as a demo user, and
`seed.sh restart <user> <agent>` restarts an agent (for example to reset
web-app's remote browser between tries).

Look at every PNG before committing: the guard only knows the strings you
gave it.

The Settings group shots are `settings-defaults`, `settings-storage`,
`settings-routing`, `settings-policy`, `settings-users`,
`settings-sandbox-permissions`, `settings-backup`, and `settings-status`. The
`terminal` shot also saves `agent-page-focus`. `settings-routing` includes Internal TLS. The
Network page's Ingress card is `network-ingress`; its capture temporarily
sets restricted mode with an ingress namespace selector, then restores the
saved setting.

Other scripted UI shots include `harness`, `harness-toolbox`,
`harness-toolbox-pull-credential`, `images-recipes`, `images-recipe-editor`,
`images-build-target`, `images-build-page`, `webhooks-list`, `new-instance`,
`new-instance-backup`, `templates-picker`, `agent-page-tags`,
`agent-page-psa-badge`, `agent-page-privileged-warning`, `agents`, and
`agents-task-starting`. Additional scripted shots include
`harness-image-override`, `new-env-bundle`, and `api-keys`.

`images-build-page` uses a fixed successful build fixture through Playwright;
it exercises the rendered build details without pushing an image.

For `agents-task-starting`, run `seed.sh tags`, then create one task agent
before capture with a toolbox tag that does not exist:

```sh
$S/seed.sh call - POST /api/instances '{"name":"starting-task-1209","agentType":"opencode","mode":"task","taskInstructions":"Wait for setup to finish and report ready.","capabilities":{"toolbox":{}},"toolsImageRepository":"ghcr.io/vadimzharov/agent-tools","toolsImageTag":"missing-docs-shot-tag"}'
node $S/capture.mjs tags agents-task-starting
```

## Not scripted

- `session-expired.png`: that view only appears in `auth.mode=proxy`.
- `gs-*.png` (Get started): taken by hand on a fresh install while writing
  those pages, following them step by step.

## Notes

- Some pages show bugs that were filed while taking these shots: #610 (the
  agent page header truncates the name), #612 (Files tab path overflow),
  #613 (the edit dialog's unshared-credential messages).
- Copy and paste on the Browser tab is checked live by the
  `agent-page-browser` shot: it pastes into the remote browser through
  noVNC's clipboard panel and logs what a remote mouse selection copies
  out (#611).
