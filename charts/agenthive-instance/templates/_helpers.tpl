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
