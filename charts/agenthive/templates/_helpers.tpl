{{/*
Validate auth.mode and return the validated value.
Three distinct error messages:
  - unset/empty: auth.mode is required
  - proxy: not implemented yet
  - anything else: not valid
*/}}
{{- define "agenthive.authMode" -}}
{{- $mode := (.Values.auth | default dict).mode | default "" -}}
{{- if not $mode -}}
{{- fail "auth.mode is required: set it to \"none\" (no authentication, everyone is admin) or \"local\" (built-in accounts). \"proxy\" (an authenticating proxy) comes in a later AgentHive version." -}}
{{- end -}}
{{- if eq $mode "proxy" -}}
{{- fail "auth.mode=proxy is not implemented in this chart version yet; use \"none\" or \"local\"" -}}
{{- end -}}
{{- if and (ne $mode "none") (ne $mode "local") -}}
{{- fail (printf "auth.mode=%s is not valid; use \"none\" or \"local\"" $mode) -}}
{{- end -}}
{{- $mode -}}
{{- end -}}
