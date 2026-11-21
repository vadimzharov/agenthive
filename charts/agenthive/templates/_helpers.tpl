{{/*
Validate auth.mode and return the validated value.
Three modes: "none", "local", "proxy".
Fails at render time with a clear message for each validation error.
*/}}
{{- define "agenthive.authMode" -}}
{{- include "agenthive.validateNetworkPolicy" . -}}
{{- $mode := (.Values.auth | default dict).mode | default "" -}}
{{- if not $mode -}}
{{- fail "auth.mode is required: set it to \"none\" (no authentication, everyone is admin), \"local\" (built-in accounts), or \"proxy\" (an authenticating proxy, see docs/security.md)" -}}
{{- end -}}
{{- if and (ne $mode "none") (ne $mode "local") (ne $mode "proxy") -}}
{{- fail (printf "auth.mode=%s is not valid; use \"none\", \"local\" or \"proxy\"" $mode) -}}
{{- end -}}
{{- if eq $mode "proxy" -}}
{{- include "agenthive.validateProxyMode" . -}}
{{- end -}}
{{- $mode -}}
{{- end -}}

{{/*
Validate proxy mode configuration. Called from agenthive.authMode.
*/}}
{{- define "agenthive.validateProxyMode" -}}
{{- $proxy := (.Values.auth | default dict).proxy | default dict -}}
{{- $trust := ($proxy | default dict).trust | default "" -}}
{{- if not $trust -}}
{{- fail "auth.proxy.trust is required for auth.mode=proxy (set to \"jwt\" or \"sharedSecret\")" -}}
{{- end -}}
{{- if eq $trust "jwt" -}}
{{- $jwt := ($proxy | default dict).jwt | default dict -}}
{{- $issuerURL := ($jwt | default dict).issuerURL | default "" -}}
{{- $jwksURL := ($jwt | default dict).jwksURL | default "" -}}
{{- if and (not $issuerURL) (not $jwksURL) -}}
{{- fail "one of auth.proxy.jwt.issuerURL or auth.proxy.jwt.jwksURL is required for auth.mode=proxy with trust=jwt" -}}
{{- end -}}
{{- $audience := ($jwt | default dict).audience | default "" -}}
{{- if not $audience -}}
{{- fail "auth.proxy.jwt.audience is required for auth.mode=proxy with trust=jwt" -}}
{{- end -}}
{{- end -}}
{{- if eq $trust "sharedSecret" -}}
{{- $ss := ($proxy | default dict).sharedSecret | default dict -}}
{{- $existingSecret := ($ss | default dict).existingSecret | default "" -}}
{{- if not $existingSecret -}}
{{- fail "auth.proxy.sharedSecret.existingSecret is required for auth.mode=proxy with trust=sharedSecret" -}}
{{- end -}}
{{- end -}}
{{- $adminGroups := ($proxy | default dict).adminGroups | default list -}}
{{- $adminUsers := ($proxy | default dict).adminUsers | default list -}}
{{- if and (or (not $adminGroups) (eq (len $adminGroups) 0)) (or (not $adminUsers) (eq (len $adminUsers) 0)) -}}
{{- fail "at least one of auth.proxy.adminGroups or auth.proxy.adminUsers must be set for auth.mode=proxy" -}}
{{- end -}}
{{- end -}}

{{- define "agenthive.validateNetworkPolicy" -}}
{{- $np := .Values.networkPolicy | default dict -}}
{{- $exposed := $np.exposedPorts | default "open" -}}
{{- if and (ne $exposed "open") (ne $exposed "restricted") -}}
{{- fail "networkPolicy.exposedPorts must be \"open\" or \"restricted\"" -}}
{{- end -}}
{{- $cilium := $np.ciliumGatewayIngress | default "auto" | toString -}}
{{- if and (ne $cilium "auto") (ne $cilium "false") -}}
{{- fail "networkPolicy.ciliumGatewayIngress must be \"auto\" or false" -}}
{{- end -}}
{{- end -}}
