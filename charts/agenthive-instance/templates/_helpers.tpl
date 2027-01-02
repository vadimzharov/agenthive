{{/*
agenthive-instance.agentName is the base name for this agent's workload --
StatefulSet (so pod <name>-0 and PVCs config-<name>-0/data-<name>-0),
Service, Ingress/HTTPRoute, server-auth Secret and the `app` label/selector
all share it. Derived as <agentType>-<NN> from agentInstance.index (two
digits, starting at 01) so a future multi-agent hive can render -02, -03
side by side in one namespace without another rename (issue #38).
agentInstance.name overrides the derivation outright: AgentHive sets it to
"opencode" for instances created before #38, since a StatefulSet's name,
selector and volumeClaimTemplates are immutable and renaming would orphan
that instance's existing PVCs.
*/}}
{{- define "agenthive-instance.agentName" -}}
{{- if .Values.agentInstance.name -}}
{{- .Values.agentInstance.name -}}
{{- else -}}
{{- printf "%s-%02d" .Values.agentType (int .Values.agentInstance.index) -}}
{{- end -}}

{{- end -}}

{{- define "agenthive-instance.agentImage" -}}
{{- if .Values.image.digest -}}
{{ printf "%s@%s" .Values.image.repository .Values.image.digest }}
{{- else -}}
{{ printf "%s:%s" .Values.image.repository .Values.image.tag }}
{{- end -}}
{{- end -}}

{{- define "agenthive-instance.imagePullSecrets" -}}
{{- with .Values.imagePullSecrets }}
imagePullSecrets:
{{ toYaml . | indent 2 }}
{{- end }}
{{- end -}}

{{/*
agenthive-instance.buildkitGCKeepStorage returns the value of BuildKit's
--oci-worker-gc-keepstorage flag, "Reserved,Free,Maximum" in decimal MB
(cmd/buildkitd/util.go stringToGCConfig). Derived from
buildkit.persistence.size: reserve 10%, keep 20% free, use at most 70%.
All three are set because a single value sets only the reserved space and
drops BuildKit's own default free-space and maximum limits (10%/20%/80% of
the volume, config/gcpolicy.go DetectDefaultGCCap). Chart quantities may use
binary or decimal units, or plain bytes. buildkit.gc.keepStorage overrides
the whole value verbatim.
*/}}
{{- define "agenthive-instance.buildkitGCKeepStorage" -}}
{{- $override := .Values.buildkit.gc.keepStorage -}}
{{- if $override -}}
{{- $override -}}
{{- else -}}
{{- $size := .Values.buildkit.persistence.size | toString -}}
{{- $number := regexFind "^[0-9]+" $size | int64 -}}
{{- $suffix := trimPrefix (printf "%d" $number) $size -}}
{{- $bytes := $number -}}
{{- if eq $suffix "Ki" -}}{{- $bytes = mul $number 1024 -}}
{{- else if eq $suffix "Mi" -}}{{- $bytes = mul $number 1048576 -}}
{{- else if eq $suffix "Gi" -}}{{- $bytes = mul $number 1073741824 -}}
{{- else if eq $suffix "Ti" -}}{{- $bytes = mul $number 1099511627776 -}}
{{- else if eq $suffix "K" -}}{{- $bytes = mul $number 1000 -}}
{{- else if eq $suffix "M" -}}{{- $bytes = mul $number 1000000 -}}
{{- else if eq $suffix "G" -}}{{- $bytes = mul $number 1000000000 -}}
{{- else if eq $suffix "T" -}}{{- $bytes = mul $number 1000000000000 -}}
{{- else if ne $suffix "" -}}{{- fail (printf "unsupported buildkit.persistence.size unit %q" $suffix) -}}
{{- end -}}
{{- printf "%d,%d,%d" (div $bytes 10000000) (div (mul $bytes 20) 100000000) (div (mul $bytes 70) 100000000) -}}
{{- end -}}
{{- end -}}

{{- define "agenthive-instance.hasStagedAgentFiles" -}}
{{- $has := false -}}
{{- range .Values.agent.files -}}
{{- if or (eq .mode "seed") (eq .mode "replace") -}}
{{- $has = true -}}
{{- end -}}
{{- end -}}
{{- if $has -}}true{{- end -}}
{{- end -}}

{{/*
agenthive-instance.taskJobName is mode: task's Job name -- <agentName>-task
by default, task.jobName overriding it (AgentHive passes "task-run" for
instances created before #38, so an Update never re-runs their Job under a
new name).
*/}}
{{- define "agenthive-instance.taskJobName" -}}
{{- if .Values.task.jobName -}}
{{- .Values.task.jobName -}}
{{- else -}}
{{- printf "%s-task" (include "agenthive-instance.agentName" .) -}}
{{- end -}}
{{- end -}}

{{- define "agenthive-instance.podLabels" -}}
{{- $labels := deepCopy (.Values.customLabels | default dict) -}}
{{- $_ := set $labels "app" (include "agenthive-instance.agentName" .) -}}
{{- if .Values.instanceId -}}
{{- $_ := set $labels "agenthive.io/instance-id" .Values.instanceId -}}
{{- else -}}
{{- $_ := unset $labels "agenthive.io/instance-id" -}}
{{- end -}}
{{- if .Values.buildkit.enabled -}}
{{- $_ := set $labels "agenthive.io/buildkit-client" "true" -}}
{{- else -}}
{{- $_ := unset $labels "agenthive.io/buildkit-client" -}}
{{- end -}}
{{- toYaml $labels -}}
{{- end -}}

{{- define "agenthive-instance.taskPodLabels" -}}
{{- $labels := deepCopy (.Values.customLabels | default dict) -}}
{{- $_ := set $labels "app" (include "agenthive-instance.taskJobName" .) -}}
{{- if .Values.instanceId -}}
{{- $_ := set $labels "agenthive.io/instance-id" .Values.instanceId -}}
{{- else -}}
{{- $_ := unset $labels "agenthive.io/instance-id" -}}
{{- end -}}
{{- if .Values.buildkit.enabled -}}
{{- $_ := set $labels "agenthive.io/buildkit-client" "true" -}}
{{- else -}}
{{- $_ := unset $labels "agenthive.io/buildkit-client" -}}
{{- end -}}
{{- toYaml $labels -}}
{{- end -}}

{{/*
agenthive-instance.agentWorkdir is where the claude/codex terminal (and
task-mode run) starts (issue #46). The vendor node:22-alpine image has no
WORKDIR, so without this the agent starts in / and can't see the cloned
repo. A single repo cloned into a subdirectory (cloneRepo.repos[0].dir
set) starts inside that repo; anything else -- no clone, a repo cloned
straight into the workspace root, or several repos side by side -- starts
in /workspace itself.
*/}}
{{- define "agenthive-instance.agentWorkdir" -}}
{{- if and .Values.cloneRepo.enabled (eq (len .Values.cloneRepo.repos) 1) (index .Values.cloneRepo.repos 0).dir -}}
{{- printf "/workspace/%s" (index .Values.cloneRepo.repos 0).dir -}}
{{- else -}}
/workspace
{{- end -}}
{{- end -}}

{{/*
Agent toolchain (issue #102). Every agent container gets two layers:

- the agent-runtime (runtimeImage, agents/agent-runtime) -- ALWAYS mounted,
  and the only source of what the pod needs to boot and serve its terminal:
  tini, su-exec, tmux, ttyd, terminfo and procps ps. Agent CLIs come
  from their definitions.
  Its binaries run through wrappers that use the runtime's own musl loader
  and libraries, so nothing of it goes on LD_LIBRARY_PATH and no toolbox
  (ours, a user-built one, or none) can break the terminal.
- the toolbox (toolsImage, agents/agent-tools or a user-built image with
  the same /opt/agent-tools + /opt/agent-tools-root layout) -- OPTIONAL,
  toolbox.enabled. Only adds tools: its directories go on PATH after the
  runtime's, and LD_LIBRARY_PATH/GIT_EXEC_PATH/ICU_DATA/include paths point
  into it. Nothing in the pod's startup depends on what it contains.

Both are delivered the same way (toolsDeliveryMode): copied into an
emptyDir by an initContainer, or mounted as image volumes.
*/}}
{{- define "agenthive-instance.runtimeDir" -}}
{{- if eq .Values.toolsDeliveryMode "image-volume" -}}
/mnt/agent-runtime-image/opt/agent-runtime
{{- else -}}
/opt/agent-runtime
{{- end -}}
{{- end -}}

{{- define "agenthive-instance.runtimeMount" -}}
{{- ternary "/mnt/agent-runtime-image" "/opt/agent-runtime" (eq .Values.toolsDeliveryMode "image-volume") -}}
{{- end -}}

{{- define "agenthive-instance.toolsMount" -}}
{{- ternary "/mnt/agent-tools-image" "/opt/agent-tools" (eq .Values.toolsDeliveryMode "image-volume") -}}
{{- end -}}

{{- define "agenthive-instance.toolsBin" -}}
{{- if eq .Values.toolsDeliveryMode "image-volume" -}}
/mnt/agent-tools-image/opt/agent-tools
{{- else -}}
/opt/agent-tools
{{- end -}}
{{- end -}}

{{- define "agenthive-instance.toolsRoot" -}}
{{- if eq .Values.toolsDeliveryMode "image-volume" -}}
/mnt/agent-tools-image/opt/agent-tools-root
{{- else -}}
/opt/agent-tools/root
{{- end -}}
{{- end -}}

{{/* PID 1 of every agent container: the runtime's static tini. */}}
{{- define "agenthive-instance.tini" -}}
{{- include "agenthive-instance.runtimeDir" . }}/bin/tini
{{- end -}}

{{- define "agenthive-instance.runtimeImageRef" -}}
{{- if or (not .Values.runtimeImage.repository) (not .Values.runtimeImage.tag) -}}
{{- fail "runtimeImage.repository/tag is not set -- every agent pod needs the agent-runtime image (agents/agent-runtime) to boot" -}}
{{- end -}}
{{- printf "%v:%v" .Values.runtimeImage.repository .Values.runtimeImage.tag -}}
{{- end -}}

{{- define "agenthive-instance.toolsImageRef" -}}
{{- printf "%v:%v" .Values.toolsImage.repository .Values.toolsImage.tag -}}
{{- end -}}

{{/*
agenthive-instance.toolchainEnv: the env entries every agent container
shares. Called with (dict "ctx" $ "cliBin" <path>|"" "extraPath" <list>):
cliBin is the bin/ of the agent CLI installed from npm (#640), if any.
*/}}
{{- define "agenthive-instance.toolchainEnv" -}}
{{- $ := .ctx -}}
{{- $rt := include "agenthive-instance.runtimeDir" $ -}}
{{- $tb := $.Values.toolbox.enabled -}}
{{- $bin := include "agenthive-instance.toolsBin" $ -}}
{{- $root := include "agenthive-instance.toolsRoot" $ -}}
{{- $path := list "/opt/agenthive/bin" -}}
{{- /* The ah CLI (#1185), right after the AgentHive wrappers. */ -}}
{{- if include "agenthive-instance.ahEnabled" $ }}{{ $path = append $path "/opt/agenthive/cli" }}{{ end -}}
{{- $path = append $path (printf "%s/bin" $rt) -}}
{{- /* The agent CLI installed from npm (#640), ahead of the toolbox. */ -}}
{{- if .cliBin }}{{ $path = append $path .cliBin }}{{ end -}}
{{- range .extraPath }}{{ $path = append $path . }}{{ end -}}
{{- if $tb -}}
{{- $path = append $path (printf "%s/bin" $bin) -}}
{{- range list "usr/local/sbin" "usr/local/bin" "usr/sbin" "usr/bin" "sbin" "bin" }}{{ $path = append $path (printf "%s/%s" $root .) }}{{ end -}}
{{- end -}}
{{- $path = concat $path (list "/usr/local/sbin" "/usr/local/bin" "/usr/sbin" "/usr/bin" "/sbin" "/bin") -}}
# Runtime first (its bin/ holds only tini, the su-exec/tmux/ttyd/ps
# wrappers, xdg-open and the agent CLI), so the terminal and the agent
# never depend on what a toolbox ships; toolbox tools after it.
- name: PATH
  value: {{ join ":" $path | quote }}
# Stashed so /etc/profile.d/agenthive-path.sh can restore it for login
# shells (see agenthive-path-configmap.yaml).
- name: AGENTHIVE_PATH
  value: {{ join ":" $path | quote }}
# ncurses (tmux, ttyd's pty, vim, ...) only looks in compiled-in terminfo
# locations, none of which exist in the vendor images -- tmux/ttyd fail
# with "can't find terminfo database" without this (see AGENTS.md).
- name: TERMINFO_DIRS
  value: "{{ $rt }}/root/etc/terminfo:{{ $rt }}/root/usr/share/terminfo{{ if $tb }}:{{ $root }}/etc/terminfo:{{ $root }}/usr/share/terminfo{{ end }}"
{{- if $tb }}
# The toolbox's binaries are dynamically linked against its own prefixed
# root -- the runtime's never are (see agents/agent-runtime), so only the
# toolbox's libraries go here.
- name: LD_LIBRARY_PATH
  value: "{{ $root }}/lib:{{ $root }}/usr/lib"
- name: C_INCLUDE_PATH
  value: {{ $root }}/usr/include
- name: CPLUS_INCLUDE_PATH
  value: {{ $root }}/usr/include
- name: LIBRARY_PATH
  value: "{{ $root }}/usr/lib:{{ $root }}/lib"
# git's remote-https helper lives outside its normal exec-path lookup --
# without this, `git clone https://...` fails with "remote helper 'https'
# aborted".
- name: GIT_EXEC_PATH
  value: {{ $root }}/usr/libexec/git-core
# The toolbox's Node/npm use Alpine's shared ICU, whose data sits under the
# prefixed root -- without this `npm install` fails with "Icu error" (issue
# #61). `current` is a version-independent symlink agent-tools creates.
- name: ICU_DATA
  value: {{ $root }}/usr/share/icu/current
{{- end }}
{{- end -}}

{{/*
agenthive-instance.passwdInitContainer: the passwd-init init container that
generates /etc/passwd and /etc/group with the correct user entry for UID 1000.
Called with (dict "ctx" . "withHome" true|false).

When withHome is true (StatefulSet, task Job): also pre-creates parent
directories under the home volume so the agent user can write anywhere
under ~/.local, ~/.config, etc. The home volume is mounted for this.

When withHome is false (clone Job): only generates passwd/group files.
No home volume is available in the clone Job.

The output is a single init container YAML block (no leading `initContainers:`
key), ready to be merged into a list with nindent.
*/}}
{{- define "agenthive-instance.passwdInitContainer" -}}
{{- $ := .ctx -}}
{{- $homeDir := printf "/home/%s" $.Values.agentType -}}
- name: passwd-init
  image: "{{ $.Values.image.repository }}:{{ $.Values.image.tag }}"
  {{- if $.Values.egressProxy.enabled }}
  env:
    {{- include "agenthive-instance.egressProxyEnv" $ | nindent 4 }}
  {{- end }}
  securityContext:
    {{- if $.Values.readOnlyRootFilesystem }}
    readOnlyRootFilesystem: true
    {{- end }}
    runAsUser: 1000
    runAsGroup: 1000
    runAsNonRoot: true
    allowPrivilegeEscalation: false
    capabilities:
      drop: ["ALL"]
  command:
    - sh
    - -c
    - |
      set -eu
      AGENT_USER={{ $.Values.agentType }}
      HOME_DIR=/home/{{ $.Values.agentType }}
      # Copy image's /etc/passwd, drop any UID 1000 line, then append
      # the correct agent user entry.
      awk -F: '$3 != 1000' /etc/passwd > /tmp/passwd-overlay/passwd
      echo "${AGENT_USER}:x:1000:1000::${HOME_DIR}:/bin/sh" >> /tmp/passwd-overlay/passwd
      # Copy image's /etc/group, drop any GID 1000 line, then append
      # the correct agent group entry.
      awk -F: '$3 != 1000' /etc/group > /tmp/passwd-overlay/group
      echo "${AGENT_USER}:x:1000:" >> /tmp/passwd-overlay/group
{{- if .withHome }}
      # Pre-create parent directories of every nested mount under home
      # so they stay owned by UID 1000 (this init container runs as 1000).
      # Without this, the runtime creates them as root when the subPath
      # mount is applied, making ~/.local/bin, ~/.local/state, etc.
      # unwritable for the agent user.
      mkdir -p "${HOME_DIR}/.local/share" "${HOME_DIR}/.local/state" "${HOME_DIR}/.local/bin"
      mkdir -p "${HOME_DIR}/.config" "${HOME_DIR}/.claude" "${HOME_DIR}/.codex"
      mkdir -p "${HOME_DIR}/.agents/skills" "${HOME_DIR}/.cache" "${HOME_DIR}/.ssh"
{{- if .withData }}
      # Prepare retained data directories as UID 1000 before subPath mounts
      # are applied. mkdir -p is idempotent and leaves existing contents
      # and ownership untouched.
      DATA_ROOT=/tmp/home-keep-data
{{- range $folder := $.Values.keepHomeFolders }}
      mkdir -p "$DATA_ROOT/home-keep/{{ $folder }}"
      mkdir -p "$(dirname "${HOME_DIR}/{{ $folder }}")"
{{- if eq $folder ".local" }}
      mkdir -p "$DATA_ROOT/home-keep/.local/share" "$DATA_ROOT/home-keep/.local/state" "$DATA_ROOT/home-keep/.local/bin"
{{- end }}
{{- range $managedPath := (list $.Values.agent.paths.config $.Values.agent.paths.data $.Values.agent.paths.skills (printf "%s/.local/share/code-server" $homeDir)) }}
{{- if hasPrefix (printf "%s/" (printf "%s/%s" $homeDir $folder)) $managedPath }}
{{- $nestedPath := trimPrefix (printf "%s/" (printf "%s/%s" $homeDir $folder)) $managedPath }}
      mkdir -p "$DATA_ROOT/home-keep/{{ $folder }}/"{{ include "agenthive-instance.shellQuote" $nestedPath }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
  volumeMounts:
    {{- if $.Values.readOnlyRootFilesystem }}
    - name: tmp
      mountPath: /tmp
    {{- end }}
    - name: passwd-overlay
      mountPath: /tmp/passwd-overlay
{{- if .withHome }}
    - name: home
      mountPath: /home/{{ $.Values.agentType }}
{{- end }}
{{- if .withData }}
    - name: data
      mountPath: /tmp/home-keep-data
{{- end }}
{{- end -}}

{{/* shellQuote returns one POSIX shell word, including paths with quotes. */}}
{{- define "agenthive-instance.shellQuote" -}}
'{{ replace "'" "'\"'\"'" . }}'
{{- end -}}

{{/*
agenthive-instance.passwdOverlayVolume: the emptyDir volume for the
passwd-init overlay. Renders a single volume entry (no leading `volumes:`
key), ready to be merged with nindent.
*/}}
{{- define "agenthive-instance.passwdOverlayVolume" -}}
- name: passwd-overlay
  emptyDir: {}
{{- end -}}

{{/* volumeMounts entries for the runtime (always) and toolbox (optional). */}}
{{- define "agenthive-instance.toolchainMounts" -}}
- name: agent-runtime
  mountPath: {{ include "agenthive-instance.runtimeMount" . }}
  readOnly: true
{{- if .Values.toolbox.enabled }}
- name: agent-tools
  mountPath: {{ include "agenthive-instance.toolsMount" . }}
  readOnly: true
{{- end }}
{{- end -}}

{{- define "agenthive-instance.gentleCopyScript" -}}
{{- .Files.Get "files/gentle-copy.sh" -}}
{{- end -}}

{{/*
The whole `initContainers:` key for copy delivery (empty for image-volume):
populates the agent-runtime emptyDir, and the agent-tools one when the
toolbox is on, so the main container -- the unmodified vendor image --
gets them without anything baked in.
*/}}
{{- define "agenthive-instance.toolchainInitContainers" -}}
{{- if ne .Values.toolsDeliveryMode "image-volume" }}
initContainers:
  {{- include "agenthive-instance.toolchainInitContainerItems" . }}
{{- end }}
{{- end -}}

{{/* Just the init container list items (no `initContainers:` key), for use
   in templates that need to merge additional init containers (e.g. the
   browser native sidecar in task-job.yaml). */}}
{{- define "agenthive-instance.toolchainInitContainerItems" -}}
{{- if ne .Values.toolsDeliveryMode "image-volume" }}
  - name: agent-runtime-copy
    image: {{ include "agenthive-instance.runtimeImageRef" . | quote }}
    securityContext:
      {{- if .Values.readOnlyRootFilesystem }}
      readOnlyRootFilesystem: true
      {{- end }}
      runAsUser: 1000
      runAsGroup: 1000
      runAsNonRoot: true
      allowPrivilegeEscalation: false
      capabilities:
        drop: ["ALL"]
    command:
      - sh
      - -c
      - |
        set -euo pipefail
        {{- include "agenthive-instance.gentleCopyScript" . | nindent 8 }}
        copy_tree /opt/agent-runtime /mnt/agent-runtime --exclude=./root/lib/apk/exec
    volumeMounts:
      {{- if .Values.readOnlyRootFilesystem }}
      - name: tmp
        mountPath: /tmp
      {{- end }}
      - name: agent-runtime
        mountPath: /mnt/agent-runtime
  {{- if .Values.toolbox.enabled }}
  - name: agent-tools-copy
    image: {{ include "agenthive-instance.toolsImageRef" . | quote }}
    securityContext:
      {{- if .Values.readOnlyRootFilesystem }}
      readOnlyRootFilesystem: true
      {{- end }}
      runAsUser: 1000
      runAsGroup: 1000
      runAsNonRoot: true
      allowPrivilegeEscalation: false
      capabilities:
        drop: ["ALL"]
    command:
      - sh
      - -c
      - |
        set -euo pipefail
        {{- include "agenthive-instance.gentleCopyScript" . | nindent 8 }}
        copy_tree /opt/agent-tools /mnt/agent-tools
        mkdir -p /mnt/agent-tools/root
        copy_tree /opt/agent-tools-root /mnt/agent-tools/root --exclude=./lib/apk/exec
    volumeMounts:
      {{- if .Values.readOnlyRootFilesystem }}
      - name: tmp
        mountPath: /tmp
      {{- end }}
      - name: agent-tools
        mountPath: /mnt/agent-tools
  {{- end }}
{{- end }}
{{- end -}}

{{/* Buildkit agent-side volumes: client TLS secret + buildctl wrapper ConfigMap. */}}
{{- define "agenthive-instance.buildkitVolumes" -}}
{{- if and .Values.buildkit.enabled .Values.buildkit.tls }}
- name: buildkit-client-tls
  secret:
    secretName: {{ .Values.buildkit.tls.clientSecretName }}
- name: buildctl-wrapper
  configMap:
    name: {{ .Release.Name }}-buildctl-wrapper
    defaultMode: 0755
{{- end }}
{{- end -}}

{{/* Buildkit agent-side env vars (BUILDKIT_TLS_DIR). Only rendered when
   buildkit is enabled. Output starts with a newline so it can be used
   with nindent after the last env entry. */}}
{{- define "agenthive-instance.buildkitEnv" -}}
{{- if and .Values.buildkit.enabled .Values.buildkit.tls }}
- name: BUILDKIT_TLS_DIR
  value: /etc/buildkit-tls
{{- end }}
{{- end -}}

{{/* Buildkit agent-side volume mounts: client TLS certs + buildctl wrapper.
   Only rendered when buildkit is enabled. */}}
{{- define "agenthive-instance.buildkitMounts" -}}
{{- if and .Values.buildkit.enabled .Values.buildkit.tls }}
- name: buildkit-client-tls
  mountPath: /etc/buildkit-tls
  readOnly: true
- name: buildctl-wrapper
  mountPath: /opt/agenthive/bin/buildctl
  subPath: buildctl
{{- end }}
{{- end -}}

{{/* `volumes:` entries for the runtime (always) and toolbox (optional). */}}
{{- define "agenthive-instance.toolchainVolumes" -}}
{{- $iv := eq .Values.toolsDeliveryMode "image-volume" -}}
{{- if $iv }}
- name: agent-runtime
  image:
    reference: {{ include "agenthive-instance.runtimeImageRef" . | quote }}
    pullPolicy: IfNotPresent
{{- else }}
- name: agent-runtime
  emptyDir: {}
{{- end }}
{{- if .Values.toolbox.enabled }}
{{- if $iv }}
- name: agent-tools
  image:
    reference: {{ include "agenthive-instance.toolsImageRef" . | quote }}
    pullPolicy: IfNotPresent
{{- else }}
- name: agent-tools
  emptyDir: {}
{{- end }}
{{- end }}
{{- end -}}

{{/* Ordered user-visible environment variables for each agent workload. */}}
{{- define "agenthive-instance.customEnv" -}}
{{- range .Values.customEnv }}
- name: {{ .name | quote }}
  value: {{ .value | quote }}
{{- end }}
{{- if (.Values.agenthiveAccess | default dict).enabled }}
- name: AGENTHIVE_URL
  value: {{ .Values.agenthiveAccess.apiURL | quote }}
- name: AGENTHIVE_INSTANCE_ID
  value: {{ .Values.instanceId | quote }}
{{- end }}
{{- if (.Values.agenthiveDocs | default dict).enabled }}
- name: AGENTHIVE_DOCS_URL
  value: {{ .Values.agenthiveDocs.docsURL | quote }}
{{- end }}
{{- end }}

{{- define "agenthive-instance.caEnv" -}}
{{- if (.Values.agenthiveCA | default dict).enabled }}
- name: AGENTHIVE_CA_FILE
  value: /etc/agenthive/ca/ca.crt
{{- end }}
{{- end }}

{{- define "agenthive-instance.caMount" -}}
{{- if (.Values.agenthiveCA | default dict).enabled }}
- name: agenthive-ca
  mountPath: /etc/agenthive/ca
  readOnly: true
{{- end }}
{{- end }}

{{- define "agenthive-instance.caVolume" -}}
{{- if (.Values.agenthiveCA | default dict).enabled }}
- name: agenthive-ca
  configMap:
    name: agenthive-ca
    optional: true
{{- end }}
{{- end }}

{{/*
agenthive-instance.skillFiles returns the list of file names for a given
skill: always "SKILL.md", plus every file under files/skills/<name>/ in the
chart. Used by skill-configmaps.yaml (ConfigMap data keys) and by the
Codex per-file subPath mounts in statefulset.yaml / task-job.yaml. The
single source prevents the ConfigMap and mount lists from drifting.

Called with (dict "ctx" $ "name" "browser").
*/}}
{{- define "agenthive-instance.skillFiles" -}}
{{- $ := .ctx -}}
{{- $name := .name -}}
SKILL.md
{{- range $path, $_ := $.Files.Glob (printf "files/skills/%s/*" $name) }}
{{ base $path }}
{{- end }}
{{- end -}}

{{- define "agenthive-instance.agentCommands" -}}
# Generated by AgentHive from the agent definition (#639). Arguments were
# shell-quoted by shArg; $VARs inside them expand when a function runs.
agent_kind={{ .Values.agent.interactive.kind | default "terminal" | quote }}
# The pod's main UI command ("web" agents) or the TUI ("terminal" agents).
agent_interactive() {
    exec {{ .Values.agent.interactive.command }}
}
# Same command as agent_interactive but runs in the background (no exec).
# Used by the supervisor loop so the shell can restart the agent process
# without replacing itself (#1018). The supervisor (agent_supervise, from
# agent-supervisor.sh) owns all signal handling — this function only
# starts the command and waits for it.
agent_interactive_child() {
    {{ .Values.agent.interactive.command }} &
    child=$!
    rc=0
    # Guarded: the entrypoint runs under `set -e`, and wait returns >128
    # when the supervisor's HUP trap fires (#1018).
    wait "$child" || rc=$?
    return "$rc"
}
# What a terminal tab runs (agenthive-session).
agent_terminal() {
{{- with .Values.agent.interactive.terminal }}
    exec {{ .command }}
{{- else }}
    agent_interactive
{{- end }}
}
# Task mode: run once with the instructions.
#
# The CLI runs in its own session (setsid) from a small script written to
# $tdir, so its process group holds the CLI and everything it starts. The
# handoff watcher (#1166, files/task-handoff-watcher.sh) ends that group when
# a valid handoff exists and the CLI has printed nothing for
# AGENTHIVE_TASK_IDLE_SECONDS (300), or the Job deadline is under 30s away.
# The CLI's output goes through tee into $tdir/out.log, which the watcher
# watches for growth; the container log itself is unchanged.
agent_task() {
    tdir=/tmp/.agenthive-task
    rm -rf "$tdir"
    mkdir -p "$tdir"
    deadline=0
    if [ -s /tmp/.agenthive-task-start/epoch ] && [ "${TASK_TIMEOUT_SECONDS:-0}" -gt 0 ] 2>/dev/null; then
        deadline=$(( $(cat /tmp/.agenthive-task-start/epoch) + TASK_TIMEOUT_SECONDS ))
    fi
    cat > "$tdir/cli.sh" <<'AGENTHIVE_TASK_CLI'
printf '%s\n' "$$" > "$1/pgid"
rc=0
{{- if .Values.agent.task.outputProjector }}
{{ .Values.agent.task.command }} {{ .Values.agent.task.outputArgs }} -- "$AGENT_TASK_INSTRUCTIONS" 2>&1 || rc=$?
{{- else }}
{{ .Values.agent.task.command }} -- "$AGENT_TASK_INSTRUCTIONS" || rc=$?
{{- end }}
printf '%s\n' "$rc" > "$1/cli.rc"
: > "$1/cli.done"
exit "$rc"
AGENTHIVE_TASK_CLI
{{- if .Values.agent.task.outputProjector }}
    setsid sh "$tdir/cli.sh" "$tdir" | tee -a "$tdir/out.log" | node -e {{ .Values.agent.task.outputProjector }} &
{{- else }}
    setsid sh "$tdir/cli.sh" "$tdir" 2>&1 | tee -a "$tdir/out.log" &
{{- end }}
    child=$!
    i=0
    while [ ! -s "$tdir/pgid" ] && [ "$i" -lt 100 ] && kill -0 "$child" 2>/dev/null; do sleep 0.1; i=$((i + 1)); done
    pgid=$(cat "$tdir/pgid" 2>/dev/null || :)
    trap 'if [ -n "$pgid" ]; then kill -TERM -"$pgid" 2>/dev/null || true; fi; kill -TERM "$child" 2>/dev/null || true' TERM INT
    watcher=""
    if [ -n "$pgid" ]; then
        sh /etc/agent-entrypoint/task-handoff-watcher.sh "$pgid" "${AGENTHIVE_HANDOFF_FILE:-}" "${AGENTHIVE_HANDOFF_MAX_BYTES:-8192}" "$tdir/out.log" "${AGENTHIVE_TASK_IDLE_SECONDS:-300}" "$deadline" "$tdir/ended-by" "${AGENTHIVE_TASK_WATCH_POLL_SECONDS:-3}" 10 "$tdir/cli.done" "$child" &
        watcher=$!
    fi
    rc=0
    wait "$child" || rc=$?
    trap - TERM INT
    if [ -n "$watcher" ]; then wait "$watcher" 2>/dev/null || true; fi
    # The CLI's own exit code, not tee's or the projector's. None: the group
    # was killed (by the watcher or a TERM).
    if [ -s "$tdir/cli.rc" ]; then rc=$(cat "$tdir/cli.rc"); elif [ "$rc" -eq 0 ]; then rc=143; fi
    nonce=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
    if [ "$(cat "$tdir/ended-by" 2>/dev/null)" = handoff ]; then
        # Read by the controller only when the handoff frame with the same
        # nonce follows on the next line.
        printf 'AGENTHIVE-ENDED-BY handoff %s\n' "$nonce"
        rc=0
    fi
    if [ -f "${AGENTHIVE_HANDOFF_FILE:-}" ]; then
        size=$(wc -c < "$AGENTHIVE_HANDOFF_FILE" | tr -d ' ')
        printf 'AGENTHIVE-HANDOFF-BEGIN %s\n' "$nonce"
        if [ "$size" -gt "${AGENTHIVE_HANDOFF_MAX_BYTES:-8192}" ]; then
            printf 'AGENTHIVE-HANDOFF-OVER-LIMIT %s %s\n' "$nonce" "$size"
        else
            base64 < "$AGENTHIVE_HANDOFF_FILE" | tr -d '\n'
            printf '\nAGENTHIVE-HANDOFF-END %s ' "$nonce"
            sha256sum "$AGENTHIVE_HANDOFF_FILE" | cut -d ' ' -f 1
        fi
    fi
    rm -rf "$tdir"
    exit "$rc"
}
{{- end }}

{{/*
agenthive-instance.cliInstallInitContainer installs the agent CLI from its
definition's pinned npm package (#640) onto the data volume, once per
version (files/agent-cli-install.sh). Rendered only for npm definitions
(.Values.agent.cli set). Runs on the definition's base image (node + npm).
*/}}
{{- define "agenthive-instance.cliInstallInitContainer" -}}
{{- $cli := .Values.agent.cli -}}
{{- if $cli }}
- name: agent-cli-install
  image: {{ $cli.baseImage | quote }}
  command: ["/bin/sh", "/etc/agent-entrypoint/agent-cli-install.sh"]
  # npm's error output reaches the instance's status message on failure.
  terminationMessagePolicy: FallbackToLogsOnError
  env:
    - name: CLI_PACKAGE
      value: {{ $cli.package | quote }}
    - name: CLI_VERSION
      value: {{ $cli.version | quote }}
    - name: CLI_INTEGRITY
      value: {{ $cli.integrity | default "" | quote }}
    - name: CLI_IGNORE_SCRIPTS
      value: {{ $cli.ignoreScripts | default false | quote }}
    - name: CLI_BIN
      value: {{ $cli.bin | default "" | quote }}
    - name: AGENT_CLI_DIR
      value: {{ printf "%s/agent-cli" .Values.agent.paths.data | quote }}
    - name: HOME
      value: /tmp/cli-install
    - name: TMPDIR
      value: /tmp/cli-install
    - name: NPM_CONFIG_CACHE
      value: /tmp/cli-install/npm-cache
    {{- if .Values.npmRegistry }}
    - name: NPM_CONFIG_REGISTRY
      value: {{ .Values.npmRegistry | quote }}
    {{- end }}
  securityContext:
    {{- if .Values.readOnlyRootFilesystem }}
    readOnlyRootFilesystem: true
    {{- end }}
    runAsUser: 1000
    runAsGroup: 1000
    runAsNonRoot: true
    allowPrivilegeEscalation: false
    capabilities:
      drop: ["ALL"]
  volumeMounts:
    - name: cli-install-tmp
      mountPath: /tmp/cli-install
    - name: data
      mountPath: {{ .Values.agent.paths.data }}
    - name: agent-entrypoint
      mountPath: /etc/agent-entrypoint
      readOnly: true
  resources:
    {{- toYaml .Values.resources | nindent 4 }}
{{- end }}
{{- end -}}

{{/*
ah CLI and the instance API key file (#1185): only for agents with the
AgentHive access capability. The ah-install init container runs the
linux/amd64 `ah` build shipped in the AgentHive image itself (distroless,
no cp: `ah install` copies itself), so the CLI always matches the server
that rendered the pod. The key Secret is mounted as a file so agents don't
need it in the environment; `ah` reads the mounted key file.
*/}}
{{- define "agenthive-instance.ahEnabled" -}}
{{- $access := .Values.agenthiveAccess | default dict -}}
{{- if and $access.enabled ($access.cliImage | default dict).repository -}}true{{- end -}}
{{- end -}}

{{- define "agenthive-instance.ahInstallInitContainer" -}}
{{- $ctx := .ctx | default . -}}
{{- $proxyOnly := .proxyOnly | default false -}}
{{- $access := $ctx.Values.agenthiveAccess | default dict -}}
{{- if and (or $ctx.Values.egressProxy.enabled (and (not $proxyOnly) $access.enabled)) ($access.cliImage | default dict).repository }}
{{- $img := $access.cliImage }}
- name: ah-install
  image: {{ printf "%s:%s" $img.repository ($img.tag | default "latest") | quote }}
  {{- with $img.pullPolicy }}
  imagePullPolicy: {{ . }}
  {{- end }}
{{- if $ctx.Values.egressProxy.enabled }}
  env:
    {{- include "agenthive-instance.egressProxyEnv" $ctx | nindent 4 }}
{{- end }}
  command: ["/app/cli/ah-linux-amd64", "install", "--to", "/opt/agenthive/cli"]
  securityContext:
    readOnlyRootFilesystem: true
    runAsUser: 1000
    runAsGroup: 1000
    runAsNonRoot: true
    allowPrivilegeEscalation: false
    capabilities:
      drop: ["ALL"]
  resources:
    requests:
      cpu: 10m
      memory: 16Mi
    limits:
      memory: 64Mi
  volumeMounts:
    - name: agenthive-cli
      mountPath: /opt/agenthive/cli
{{- end }}
{{- end }}

{{- define "agenthive-instance.ahMounts" -}}
{{- if include "agenthive-instance.ahEnabled" . }}
- name: agenthive-cli
  mountPath: /opt/agenthive/cli
  readOnly: true
{{- else if and .Values.egressProxy.enabled .Values.agenthiveAccess.cliImage.repository }}
- name: agenthive-cli
  mountPath: /opt/agenthive/cli
  readOnly: true
{{- end }}
{{- if (.Values.agenthiveAccess | default dict).enabled }}
- name: agenthive-access-key
  mountPath: /etc/agenthive/access
  readOnly: true
{{- end }}
{{- end }}

{{- define "agenthive-instance.ahVolumes" -}}
{{- if include "agenthive-instance.ahEnabled" . }}
- name: agenthive-cli
  emptyDir:
    sizeLimit: 64Mi
{{- else if and .Values.egressProxy.enabled .Values.agenthiveAccess.cliImage.repository }}
- name: agenthive-cli
  emptyDir:
    sizeLimit: 64Mi
{{- end }}
{{- if (.Values.agenthiveAccess | default dict).enabled }}
- name: agenthive-access-key
  secret:
    secretName: {{ .Values.agenthiveAccess.secretName | quote }}
    defaultMode: 0440
    items:
      - key: api-key
        path: api-key
{{- end }}
{{- end }}

{{/*
Validate the opt-in proxy inputs without changing disabled chart output.
*/}}
{{- define "agenthive-instance.validateEgressProxy" -}}
{{- if and .Values.egressProxy.enabled (empty .Values.egressProxy.url) -}}
{{- fail "egressProxy.url is required when egressProxy.enabled=true" -}}
{{- end -}}
{{- if and .Values.egressProxy.enabled (empty .Values.agenthiveAccess.cliImage.repository) -}}
{{- fail "agenthiveAccess.cliImage.repository is required when egressProxy.enabled=true" -}}
{{- end -}}
{{- end -}}

{{/* Proxy variables are opt-in; keep the default render byte-identical. */}}
{{- define "agenthive-instance.egressProxyEnv" -}}
{{- if .Values.egressProxy.enabled }}
- name: HTTP_PROXY
  value: {{ .Values.egressProxy.url | quote }}
- name: HTTPS_PROXY
  value: {{ .Values.egressProxy.url | quote }}
- name: NO_PROXY
  value: {{ join "," .Values.egressProxy.noProxy | quote }}
- name: http_proxy
  value: {{ .Values.egressProxy.url | quote }}
- name: https_proxy
  value: {{ .Values.egressProxy.url | quote }}
- name: no_proxy
  value: {{ join "," .Values.egressProxy.noProxy | quote }}
- name: NODE_USE_ENV_PROXY
  value: "1"
{{- end }}
{{- end -}}






{{- define "agenthive-instance.proxySSHConfigInitContainer" -}}
{{- if .Values.egressProxy.enabled }}
- name: proxy-ssh-config
  image: {{ include "agenthive-instance.runtimeImageRef" . | quote }}
  command: ["sh", "-c"]
  args:
    - |
      set -eu
      mkdir -p /tmp/ssh-staging/ssh
      chmod 700 /tmp/ssh-staging/ssh
      config=/tmp/ssh-staging/ssh/config
      touch "$config"
      if ! grep -Fq 'ProxyCommand /opt/agenthive/cli/ah proxy-connect %h %p' "$config"; then
        printf '\nHost *\n    ProxyCommand /opt/agenthive/cli/ah proxy-connect %%h %%p\n' >> "$config"
      fi
      chmod 600 "$config"
  securityContext:
    {{- if .Values.readOnlyRootFilesystem }}
    readOnlyRootFilesystem: true
    {{- end }}
    runAsUser: 1000
    runAsGroup: 1000
    runAsNonRoot: true
    allowPrivilegeEscalation: false
    capabilities:
      drop: ["ALL"]
  volumeMounts:
    - name: ssh-staging
      mountPath: /tmp/ssh-staging
{{- end }}
{{- end }}
