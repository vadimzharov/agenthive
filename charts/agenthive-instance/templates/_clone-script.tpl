{{/*
The repo clone script (issue #22), shared by the clone-repo pre-install hook
(clone-job.yaml, persistent workspaces) and the clone-repo init container of
an ephemeral-workspace task pod (task-job.yaml, #1045), so both clone paths
stage SSH keys, report and fail fast the same way. Inputs come from env vars
(REPO_COUNT, REPO_<n>_URL/_REF/_DIR), never interpolated into the script.
*/}}
{{- define "agenthive-instance.cloneScript" -}}
set -eu
deadline=$(( $(date +%s) + {{ .Values.cloneRepo.timeoutSeconds }} ))
ssh_dir=${SSH_CREDENTIAL_DIR:-/etc/opencode-secrets/ssh}
if [ -d "$ssh_dir" ]; then
  mkdir -p /tmp/ssh
  cp -rL "$ssh_dir"/. /tmp/ssh/
  chmod 700 /tmp/ssh
  find /tmp/ssh -type f -exec chmod 600 {} \;
  export GIT_SSH_COMMAND="ssh -i /tmp/ssh/id_ed25519 -o UserKnownHostsFile=/tmp/ssh/known_hosts"
fi
{{- if .Values.egressProxy.enabled }}
if [ -n "${GIT_SSH_COMMAND:-}" ]; then
  export GIT_SSH_COMMAND="$GIT_SSH_COMMAND -o ProxyCommand='/opt/agenthive/cli/ah proxy-connect %h %p'"
else
  export GIT_SSH_COMMAND="ssh -o ProxyCommand='/opt/agenthive/cli/ah proxy-connect %h %p'"
fi
{{- end }}
# One iteration per entry of cloneRepo.repos (issue #22).
# The list arrives as indexed env vars (REPO_COUNT,
# REPO_<n>_URL/_REF/_DIR -- see env below), never
# interpolated into this script, so a URL/ref can't inject
# shell. eval only ever expands a fixed variable name built
# from the integer counter; the values themselves are
# assigned, not re-evaluated.
#
# DIR is computed by AgentHive: "" means the workspace root
# itself (single repo, subdirectory option off -- the
# original behavior), otherwise /workspace/<DIR>.
#
# Idempotency checks for <target>/.git specifically, NOT
# "any content at all" (confirmed broken against a real
# instance on a block/iSCSI-backed StorageClass: a
# freshly-formatted ext2/ext3 volume already contains a
# `lost+found` entry before anything is ever written to it,
# which made an old "ls -A non-empty" check treat a
# genuinely-empty-to-the-user volume as already-cloned and
# silently skip the real git clone).
#
# Each repo is cloned into a fresh scratch directory and
# then copied into its target, rather than cloned directly
# into it -- git refuses to clone into a non-empty
# directory, and /workspace is never truly empty on a
# block/iSCSI-backed volume (lost+found again).
#
# set -e fails the Job on the first error (backoffLimit: 0
# above), so a bad URL/ref/key surfaces immediately.
#
# Per-repo report (issue #42): one line per repo reached,
# "<index> ok|skipped|failed[ <error>]", rewritten into the
# container's termination message after every repo.
# AgentHive reads it back when the Helm step fails, to show
# which repo failed and git's own error under that step. The
# error is the tail of git's stderr, newlines turned into
# \037 to keep it on one line, capped well under the 4 KiB
# termination-message limit. AgentHive strips credentials
# from URLs in it before storing it.
: > /tmp/clone-report
report() {
  printf '%s\n' "$1" >> /tmp/clone-report
  cat /tmp/clone-report > /dev/termination-log 2>/dev/null || true
}
fail() {
  if [ -n "${3:-}" ]; then
    report "$1 failed $3"
  else
    report "$1 failed $(grep -v '^Cloning into' "$2" | tail -n 6 | cut -c1-300 | tr '\n' '\037')"
  fi
  exit 1
}
n=0
while [ "$n" -lt "$REPO_COUNT" ]; do
  eval "url=\${REPO_${n}_URL}; ref=\${REPO_${n}_REF}; dir=\${REPO_${n}_DIR}"
  if [ -n "$dir" ]; then
    target="/workspace/$dir"
  else
    target=/workspace
  fi
  if [ -d "$target/.git" ]; then
    echo "$target already has a .git directory -- skipping $url (this should only ever run once, on initial install)"
    report "$n skipped"
    n=$((n + 1))
    continue
  fi
  echo "Cloning $url${ref:+ (ref $ref)} into $target"
  rm -rf "/tmp/clone-$n"
  # git's stderr goes to a file (for the report) and then
  # to the log, so `kubectl logs` still shows it.
  remaining=$((deadline - $(date +%s)))
  if [ "$remaining" -le 0 ]; then
    fail "$n" /tmp/clone-err "git clone timed out after {{ div .Values.cloneRepo.timeoutSeconds 60 }}m"
  fi
  if [ -n "$ref" ]; then
    if timeout "$remaining" git clone --branch "$ref" -- "$url" "/tmp/clone-$n" 2>/tmp/clone-err; then clone_status=0; else clone_status=$?; fi
  else
    if timeout "$remaining" git clone -- "$url" "/tmp/clone-$n" 2>/tmp/clone-err; then clone_status=0; else clone_status=$?; fi
  fi
  if [ "$clone_status" -eq 124 ] || [ "$clone_status" -eq 143 ]; then
    cat /tmp/clone-err >&2
    fail "$n" /tmp/clone-err "git clone timed out after {{ div .Values.cloneRepo.timeoutSeconds 60 }}m"
  elif [ "$clone_status" -ne 0 ]; then
    cat /tmp/clone-err >&2
    fail "$n" /tmp/clone-err
  fi
  cat /tmp/clone-err >&2
  mkdir -p "$target"
  cp -a "/tmp/clone-$n/." "$target/" 2>/tmp/clone-err || { cat /tmp/clone-err >&2; fail "$n" /tmp/clone-err; }
  rm -rf "/tmp/clone-$n"
  report "$n ok"
  n=$((n + 1))
done
{{- end }}
