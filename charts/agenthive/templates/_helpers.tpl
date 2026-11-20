{{/*
Validate auth.mode and return the validated value.
Three distinct error messages:
  - unset/empty: auth.mode is required
  - local/proxy: not implemented yet
  - anything else: not valid
*/}}
{{- define "agenthive.authMode" -}}
{{- $mode := (.Values.auth | default dict).mode | default "" -}}
{{- if not $mode -}}
{{- fail "auth.mode is required: set it to \"none\" (no authentication, everyone is admin). \"local\" (built-in accounts) and \"proxy\" (an authenticating proxy) come in a later AgentHive version." -}}
{{- end -}}
{{- if eq $mode "local" -}}
{{- fail "auth.mode=local is not implemented in this chart version yet; use \"none\"" -}}
{{- end -}}
{{- if eq $mode "proxy" -}}
{{- fail "auth.mode=proxy is not implemented in this chart version yet; use \"none\"" -}}
{{- end -}}
{{- if ne $mode "none" -}}
{{- fail (printf "auth.mode=%s is not valid; use \"none\"" $mode) -}}
{{- end -}}
{{- $mode -}}
{{- end -}}
