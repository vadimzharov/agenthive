# Settings

The **Settings** page (admins only) holds fleet-wide settings.

![Settings page](../images/settings.png)

- **Agent images** and **Agent resources**: defaults per agent type.
- **Storage**: the StorageClass for new agents' volumes.
- **Default PVC sizes**: the config, data and workspace volume sizes new
  agents get when the create dialog leaves them empty (10Gi, 40Gi and 40Gi
  out of the box). Existing agents keep their sizes.
- **Domain**: new agents get their default hostnames on it
  (`hive-<id>-ui.<domain>` and so on).
- **Routing**: whether agent URLs use Gateway API HTTPRoutes (and which
  Gateway) or Ingress, plus extra labels and annotations for every route.
- **LLM gateway endpoints**: named LLM gateways (LiteLLM or any
  OpenAI/Anthropic-compatible proxy) the create dialog can fill in.
- **User field gating**: controls which agent fields
  non-admin users may set. Toggles for hostname overrides, buildkit, and
  the k8s sandbox. A runtime-class allowlist with a default. All switches
  default to off — non-admins can only use defaults and de-escalate
  existing gated fields until an admin turns them on. See
  [Field gating](users-and-access.md#field-gating-for-non-admin-users).
- **Network policy**: choose the ingress policy for every agent namespace and configure trusted ingress peers. Changes apply to existing namespaces when saved. With `auth.mode: none`, restricted settings are ignored and the effective mode stays open.
- **Internal TLS**: view the source, readiness and trust transition for AgentHive’s in-cluster HTTPS certificate. This tile is read-only; it shows fingerprints and transition timestamps, never certificate or key data.
- **Owners**: every identity that owns agents, credentials, repositories
  or saved configs, with counts, and the name/email it last signed in
  with. Identities nobody can sign in as under the current `auth.mode`
  are marked. **Move to…** moves everything one identity owns to another
  (preview first) -- the step after switching `auth.mode`, see
  [Switching auth.mode](sign-in.md#switching-authmode).

For details about network policy modes and TLS certificate transitions, see [Network isolation](network.md) and [In-cluster HTTPS](../reference/security.md#in-cluster-https). Changes to defaults affect new agents. Routing, sandbox quota and
capability images reach an existing agent on its next edit.
