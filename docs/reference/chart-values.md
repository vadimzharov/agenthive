# AgentHive chart values

This page lists the configurable values in the AgentHive control-plane Helm
chart and the defaults from its `values.yaml`. Values are grouped by their
top-level key. An empty value means the chart default is empty; some values
are required or only used when their feature is enabled. See
[Install AgentHive](../admin/install.md) for setup guidance and the
[chart source](https://github.com/vadimzharov/agenthive/blob/main/charts/agenthive/values.yaml)
for comments and examples.

`auth.adminGroups` and `auth.adminUsers` are shared between proxy and OIDC
modes: members of a listed group, or users on the static list (by email or
username, case-insensitive), get the admin role. The legacy keys
`auth.proxy.adminGroups` and `auth.proxy.adminUsers` still work in proxy mode.
A non-empty legacy list takes precedence over its top-level counterpart;
otherwise the top-level list is used.

`auth.networkPolicy.enabled` is valid only with `auth.mode: proxy`. The chart
rejects it with `local` or `none` because it prevents requests from bypassing
the authenticating proxy.

`networkPolicy.mode` and `networkPolicy.ingressFrom` seed the live Network
policy setting the first time AgentHive starts without one; after that the
stored setting wins and changes to these values are ignored.
The removed values `networkPolicy.exposedPorts` and
`networkPolicy.ciliumGatewayIngress` are ignored at their old defaults
(`open`, `auto`) and make Helm rendering fail with any other value. Delete
them from your values before upgrading. See
[Network isolation](../admin/network.md) and [Upgrade AgentHive](../admin/upgrade.md).

`tls.internal.certManager.issuerRef` enables the optional cert-manager
certificate. Its CRDs must be installed first. `caFrom` is needed only when
the issued Kubernetes Secret does not include the CA in `ca.crt`; it selects a Kubernetes ConfigMap
or Kubernetes Secret and key in the AgentHive namespace. See
[Install AgentHive](../admin/install.md#in-cluster-https).

<!-- generated-values:start -->

### `auth`

| Value | Default |
|---|---|
| `auth.mode` | *(empty)* |
| `auth.local.enabled` | `false` |
| `auth.local.usersSecret` | `agenthive-local-users` |
| `auth.local.adminUsers` | `[admin]` |
| `auth.proxy.trust` | *(empty)* |
| `auth.proxy.jwt.header` | `Authorization` |
| `auth.proxy.jwt.issuerURL` | *(empty)* |
| `auth.proxy.jwt.jwksURL` | *(empty)* |
| `auth.proxy.jwt.audience` | *(empty)* |
| `auth.proxy.jwt.claims.subject` | `sub` |
| `auth.proxy.jwt.claims.email` | `email` |
| `auth.proxy.jwt.claims.name` | `name` |
| `auth.proxy.jwt.claims.groups` | `groups` |
| `auth.proxy.sharedSecret.existingSecret` | `agenthive-proxy-secret` |
| `auth.proxy.sharedSecret.header` | `X-AgentHive-Proxy-Auth` |
| `auth.proxy.sharedSecret.userHeader` | `Remote-User` |
| `auth.proxy.sharedSecret.emailHeader` | `Remote-Email` |
| `auth.proxy.sharedSecret.groupsHeader` | `Remote-Groups` |
| `auth.adminGroups` | `[]` |
| `auth.adminUsers` | `[]` |
| `auth.oidc.displayName` | *(empty)* |
| `auth.oidc.issuerURL` | *(empty)* |
| `auth.oidc.clientID` | *(empty)* |
| `auth.oidc.existingSecret` | *(empty)* |
| `auth.oidc.redirectURL` | *(empty)* |
| `auth.oidc.scopes` | `[openid, email, profile]` |
| `auth.oidc.sessionTTL` | `12h` |
| `auth.oidc.allowedGroups` | `[]` |
| `auth.oidc.allowedEmailDomains` | `[]` |
| `auth.oidc.claims.subject` | `sub` |
| `auth.oidc.claims.email` | `email` |
| `auth.oidc.claims.name` | `name` |
| `auth.oidc.claims.groups` | `groups` |
| `auth.oidc.caBundleKey` | *(empty)* |
| `auth.networkPolicy.enabled` | `false` |
| `auth.networkPolicy.from` | `[]` |

### `uploads`

| Value | Default |
|---|---|
| `uploads.maxFileSize` | `50Mi` |

### `networkPolicy`

| Value | Default |
|---|---|
| `networkPolicy.mode` | *(empty)* |
| `networkPolicy.ingressFrom` | `[]` |

### `image`

| Value | Default |
|---|---|
| `image.repository` | *the chart's default image repository* |
| `image.tag` | *(empty)* |
| `image.pullPolicy` | `IfNotPresent` |

### `publicURL`

| Value | Default |
|---|---|
| `publicURL` | *(empty)* |

### `imagePullSecrets`

| Value | Default |
|---|---|
| `imagePullSecrets` | `[]` |

### `replicas`

| Value | Default |
|---|---|
| `replicas` | `1` |

### `instanceDefaults`

| Value | Default |
|---|---|
| `instanceDefaults.agentResources` | `{}` |
| `instanceDefaults.toolsDeliveryMode` | `copy` |
| `instanceDefaults.toolsImage.repository` | *the chart's default image repository* |
| `instanceDefaults.toolsImage.tag` | `v0.2.2` |
| `instanceDefaults.runtimeImage.repository` | *the chart's default image repository* |
| `instanceDefaults.runtimeImage.tag` | `v0.1.2` |
| `instanceDefaults.gatewayParentRefs` | `[]` |

### `savedConfigs`

| Value | Default |
|---|---|
| `savedConfigs.size` | `5Gi` |
| `savedConfigs.storageClassName` | *(empty)* |

### `metrics`

| Value | Default |
|---|---|
| `metrics.enabled` | `false` |
| `metrics.source` | `metrics-server` |
| `metrics.interval` | `1m` |
| `metrics.storage.size` | `10Gi` |
| `metrics.storage.storageClassName` | *(empty)* |

### `resources`

| Value | Default |
|---|---|
| `resources.requests.cpu` | `100m` |
| `resources.requests.memory` | `128Mi` |
| `resources.limits.memory` | `512Mi` |

### `nodeSelector`

| Value | Default |
|---|---|
| `nodeSelector` | `{}` |

### `tolerations`

| Value | Default |
|---|---|
| `tolerations` | `[]` |

### `affinity`

| Value | Default |
|---|---|
| `affinity` | `{}` |

### `service`

| Value | Default |
|---|---|
| `service.port` | `80` |

### `ingress`

| Value | Default |
|---|---|
| `ingress.enabled` | `false` |
| `ingress.className` | *(empty)* |
| `ingress.host` | `agenthive.example.com` |
| `ingress.labels` | `{}` |
| `ingress.annotations` | `{}` |
| `ingress.tls.enabled` | `false` |
| `ingress.tls.secretName` | `agenthive-tls` |

### `httpRoute`

| Value | Default |
|---|---|
| `httpRoute.enabled` | `false` |
| `httpRoute.host` | `agenthive.example.com` |
| `httpRoute.labels` | `{}` |
| `httpRoute.annotations` | `{}` |
| `httpRoute.parentRefs` | `[]` |

### `webhooks`

| Value | Default |
|---|---|
| `webhooks.httpRoute.enabled` | `false` |
| `webhooks.httpRoute.host` | *(empty)* |
| `webhooks.httpRoute.labels` | `{}` |
| `webhooks.httpRoute.annotations` | `{}` |
| `webhooks.httpRoute.parentRefs` | `[]` |
| `webhooks.ingress.enabled` | `false` |
| `webhooks.ingress.className` | *(empty)* |
| `webhooks.ingress.host` | *(empty)* |
| `webhooks.ingress.labels` | `{}` |
| `webhooks.ingress.annotations` | `{}` |
| `webhooks.ingress.tls.enabled` | `false` |
| `webhooks.ingress.tls.secretName` | *(empty)* |

### `serviceAccount`

| Value | Default |
|---|---|
| `serviceAccount.name` | `agenthive` |

### `backup`

| Value | Default |
|---|---|
| `backup.serviceAccount.create` | `false` |
| `backup.ui.secretValues` | `true` |

### `tls`

| Value | Default |
|---|---|
| `tls.internal.enabled` | `true` |
| `tls.internal.certManager` | `{}` |

### `clusterDomain`

| Value | Default |
|---|---|
| `clusterDomain` | `cluster.local` |

### `chat`

| Value | Default |
|---|---|
| `chat.enabled` | `false` |
| `chat.storage.size` | `1Gi` |
| `chat.storage.storageClassName` | *(empty)* |
| `chat.resources` | `{}` |

### `egressProxy`

| Value | Default |
|---|---|
| `egressProxy.enabled` | `false` |
| `egressProxy.replicas` | `2` |
| `egressProxy.blockedCIDRs` | `[]` |
| `egressProxy.drainSeconds` | `600` |
| `egressProxy.resources` | `{}` |

<!-- generated-values:end -->
