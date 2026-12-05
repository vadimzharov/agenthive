{{/*
Validate auth.mode and return the validated value.
Three modes: "none", "local", "proxy".
Fails at render time with a clear message for each validation error.
*/}}
{{- define "agenthive.authMode" -}}
{{- include "agenthive.validateNetworkPolicy" . -}}
{{- $mode := (.Values.auth | default dict).mode | default "" -}}
{{- if not $mode -}}
{{- fail "auth.mode is required: set it to \"none\" (no authentication, everyone is admin), \"local\" (built-in accounts), or \"proxy\" (an authenticating proxy, see docs/admin/sign-in.md)" -}}
{{- end -}}
{{- if and (ne $mode "none") (ne $mode "local") (ne $mode "proxy") -}}
{{- fail (printf "auth.mode=%s is not valid; use \"none\", \"local\" or \"proxy\"" $mode) -}}
{{- end -}}
{{- /* auth.networkPolicy keeps requests from bypassing the authenticating
proxy (issue #672): it has no meaning without one, so refuse it instead of
silently ignoring it. */ -}}
{{- if and (ne $mode "proxy") (((.Values.auth | default dict).networkPolicy | default dict).enabled) -}}
{{- fail (printf "auth.networkPolicy.enabled applies only to auth.mode=proxy (it stops requests from bypassing the authenticating proxy); with auth.mode=%s it has no effect. Remove auth.networkPolicy.enabled or set it to false." $mode) -}}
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

{{/*
networkPolicy.* values, with their defaults applied in the template rather
than only in values.yaml: `helm upgrade --reuse-values` renders with the
*previous* chart's defaults, and charts before v0.5.2 have no networkPolicy
section, so every read must survive a missing map.
*/}}
{{- define "agenthive.exposedPorts" -}}
{{- (.Values.networkPolicy | default dict).exposedPorts | default "open" -}}
{{- end -}}

{{/*
The TLS listener defaults on even when --reuse-values carries values from a
release created before the tls block existed. Preserve an explicit false.
*/}}
{{- define "agenthive.internalTLSEnabled" -}}
{{- $tls := .Values.tls | default dict -}}
{{- $internal := $tls.internal | default dict -}}
{{- if hasKey $internal "enabled" -}}
{{- toString $internal.enabled -}}
{{- else -}}
true
{{- end -}}
{{- end -}}

{{/*
"auto" unless set. Not `default "auto"`: that would turn `false` into "auto".
*/}}
{{- define "agenthive.ciliumGatewayIngress" -}}
{{- $np := .Values.networkPolicy | default dict -}}
{{- if and (hasKey $np "ciliumGatewayIngress") (not (kindIs "invalid" $np.ciliumGatewayIngress)) -}}
{{- toString $np.ciliumGatewayIngress -}}
{{- else -}}
auto
{{- end -}}
{{- end -}}

{{- define "agenthive.validateNetworkPolicy" -}}
{{- $exposed := include "agenthive.exposedPorts" . -}}
{{- if and (ne $exposed "open") (ne $exposed "restricted") -}}
{{- fail "networkPolicy.exposedPorts must be \"open\" or \"restricted\"" -}}
{{- end -}}
{{- $cilium := include "agenthive.ciliumGatewayIngress" . -}}
{{- if and (ne $cilium "auto") (ne $cilium "false") -}}
{{- fail "networkPolicy.ciliumGatewayIngress must be \"auto\" or false" -}}
{{- end -}}
{{- end -}}
