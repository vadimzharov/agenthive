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
agenthive-instance.agentToolsImage is the image that fills the agent pod's
`agent-tools` volume (issue #102): toolsImage (the full toolbox) by default,
or runtimeImage (the minimal agent-runtime: boot + terminal + agent CLI,
nothing else) when toolbox.enabled is false. Both images share one layout
(/opt/agent-tools + /opt/agent-tools-root), so every PATH/TERMINFO_DIRS/
tini reference built from it is the same either way -- entries for tools
the runtime doesn't ship just point at directories that don't exist.
*/}}
{{- define "agenthive-instance.agentToolsImage" -}}
{{- if .Values.toolbox.enabled -}}
{{- printf "%v:%v" .Values.toolsImage.repository .Values.toolsImage.tag -}}
{{- else -}}
{{- if or (not .Values.runtimeImage.repository) (not .Values.runtimeImage.tag) -}}
{{- fail "toolbox.enabled is false but runtimeImage.repository/tag is not set -- the pod needs the minimal agent-runtime image to boot without the toolbox" -}}
{{- end -}}
{{- printf "%v:%v" .Values.runtimeImage.repository .Values.runtimeImage.tag -}}
{{- end -}}
{{- end -}}
