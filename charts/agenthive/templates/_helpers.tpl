{{/*
Validate auth.mode and return the validated value.
Fails at render time with a clear message for each validation error.
*/}}
{{- define "agenthive.authMode" -}}
{{- include "agenthive.validateNetworkPolicy" . -}}
{{- $mode := (.Values.auth | default dict).mode | default "" -}}
{{- $auth := .Values.auth | default dict -}}
{{- $local := $auth.local | default dict -}}
{{- $localEnabled := $local.enabled | default false -}}
{{- if not $mode -}}
{{- fail "auth.mode is required: set it to \"none\" (no authentication, everyone is admin), \"local\" (built-in accounts), \"proxy\" (an authenticating proxy), or \"oidc\" (built-in OIDC sign-in)" -}}
{{- end -}}
{{- if and (ne $mode "none") (ne $mode "local") (ne $mode "proxy") (ne $mode "oidc") -}}
{{- fail (printf "auth.mode=%s is not valid; use \"none\", \"local\", \"proxy\" or \"oidc\"" $mode) -}}
{{- end -}}
{{- /* auth.networkPolicy keeps requests from bypassing the authenticating
proxy (issue #672): it has no meaning without one, so refuse it instead of
silently ignoring it. */ -}}
{{- if and (ne $mode "proxy") (((.Values.auth | default dict).networkPolicy | default dict).enabled) -}}
{{- fail (printf "auth.networkPolicy.enabled applies only to auth.mode=proxy (it stops requests from bypassing the authenticating proxy); with auth.mode=%s it has no effect. Remove auth.networkPolicy.enabled or set it to false." $mode) -}}
{{- end -}}
{{- if and $localEnabled (or (eq $mode "none") (eq $mode "proxy")) -}}
{{- fail "auth.local.enabled can only be used with auth.mode=oidc or auth.mode=local" -}}
{{- end -}}
{{- if eq $mode "proxy" -}}
{{- include "agenthive.validateProxyMode" . -}}
{{- end -}}
{{- if eq $mode "oidc" -}}
{{- include "agenthive.validateOIDCMode" . -}}
{{- end -}}
{{- $mode -}}
{{- end -}}

{{/*
Validate OIDC mode configuration. Called from agenthive.authMode.
*/}}
{{- define "agenthive.validateOIDCMode" -}}
{{- $oidc := (.Values.auth | default dict).oidc | default dict -}}
{{- range $field := list "issuerURL" "clientID" "existingSecret" "redirectURL" -}}
{{- if not (get $oidc $field | default "") -}}
{{- fail (printf "auth.oidc.%s is required for auth.mode=oidc" $field) -}}
{{- end -}}
{{- end -}}
{{- $auth := .Values.auth | default dict -}}
{{- $proxy := $auth.proxy | default dict -}}
{{- $adminGroups := $proxy.adminGroups | default $auth.adminGroups | default list -}}
{{- $adminUsers := $proxy.adminUsers | default $auth.adminUsers | default list -}}
{{- $local := $auth.local | default dict -}}
{{- if and (not ($local.enabled | default false)) (or (not $adminGroups) (eq (len $adminGroups) 0)) (or (not $adminUsers) (eq (len $adminUsers) 0)) -}}
{{- fail "at least one of auth.adminGroups or auth.adminUsers must be set for auth.mode=oidc" -}}
{{- end -}}
{{- end -}}

{{/*
Validate proxy mode configuration. Called from agenthive.authMode.
*/}}
{{- define "agenthive.validateProxyMode" -}}
{{- $auth := .Values.auth | default dict -}}
{{- $proxy := $auth.proxy | default dict -}}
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
{{- $adminGroups := ($proxy | default dict).adminGroups | default $auth.adminGroups | default list -}}
{{- $adminUsers := ($proxy | default dict).adminUsers | default $auth.adminUsers | default list -}}
{{- if and (or (not $adminGroups) (eq (len $adminGroups) 0)) (or (not $adminUsers) (eq (len $adminUsers) 0)) -}}
{{- fail "at least one of auth.proxy.adminGroups or auth.proxy.adminUsers must be set for auth.mode=proxy" -}}
{{- end -}}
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
networkPolicy.exposedPorts and networkPolicy.ciliumGatewayIngress were
removed in v0.7.7 (#683). Their old defaults ("open", "auto") are accepted
and ignored: `helm upgrade --reuse-values` renders with the *previous*
chart's values.yaml, which still contains them, so failing on the keys alone
would break every --reuse-values upgrade. Any other value was a real choice
that no longer has an effect, so it fails with upgrade guidance.
*/}}
{{- define "agenthive.validateNetworkPolicy" -}}
{{- $np := .Values.networkPolicy | default dict -}}
{{- if and (hasKey $np "exposedPorts") (not (kindIs "invalid" $np.exposedPorts)) (ne (toString $np.exposedPorts) "open") -}}
{{- fail "networkPolicy.exposedPorts was removed in v0.7.7; delete it from your values and set the network isolation mode on the Settings page (AgentHive stores it; networkPolicy.mode only seeds a new install)" -}}
{{- end -}}
{{- if and (hasKey $np "ciliumGatewayIngress") (not (kindIs "invalid" $np.ciliumGatewayIngress)) (ne (toString $np.ciliumGatewayIngress) "auto") -}}
{{- fail "networkPolicy.ciliumGatewayIngress was removed in v0.7.7; delete it from your values and set the network isolation mode on the Settings page (AgentHive stores it; networkPolicy.mode only seeds a new install)" -}}
{{- end -}}
{{- end -}}
