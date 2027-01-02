// Same-origin JSON REST API served by AgentHive's Go backend --
// identical endpoints the vanilla web/app.js UI uses, just consumed here
// with fetch + async/await instead of DOM string-building.

// Auth state, updated by login/logout handlers and checked by request().
let _authState = { loggedIn: null }; // null = unknown

// The server refuses a mutating request with a body unless it's labelled as
// JSON, so label JSON string bodies that don't set their own Content-Type.
export function withJSONContentType(options) {
  if (typeof options?.body !== "string") return options;
  const headers = new Headers(options.headers);
  if (!headers.has("Content-Type")) headers.set("Content-Type", "application/json");
  return { ...options, headers };
}

async function requestResponse(url, options) {
  const res = await fetch(url, withJSONContentType(options));
  if (!res.ok && res.status !== 204) {
    if (res.status === 401) {
      _authState.loggedIn = false;
    }
    const body = await res.json().catch(() => ({}));
    const err = new Error(body.error || `${res.status} ${res.statusText}`);
    err.status = res.status;
    err.body = body;
    if (res.status === 403 && body.fields) {
      err.fields = body.fields;
    }
    if (Array.isArray(body.errors)) err.fields = body.errors;
    throw err;
  }
  return res;
}

async function request(url, options) {
  const res = await requestResponse(url, options);
  if (res.status === 204) return null;
  // Some successful responses have no body (e.g. 202 from cancelling a
  // task): treat an empty body as null instead of failing to parse it.
  const body = await res.text();
  return body ? JSON.parse(body) : null;
}

async function requestText(url, options) {
  const res = await requestResponse(url, options);
  if (res.status === 204) return null;
  return res.text();
}

// Split a text buffer into complete lines (each ending with "\n") and the
// incomplete remainder.  Handles CRLF by normalizing "\r\n" → "\n" before
// splitting.  An empty chunk produces no complete lines and an empty
// remainder.
export function splitStreamChunks(buffer) {
  // Normalize CRLF → LF so we don't get stray "\r" at line ends.
  const normalized = buffer.replace(/\r\n/g, "\n");
  const parts = normalized.split("\n");
  // The last element after split is always the remainder (possibly "").
  const remainder = parts.pop() || "";
  return { complete: parts, remainder };
}

function sleep(ms, signal) {
  return new Promise((resolve, reject) => {
    const t = setTimeout(resolve, ms);
    signal?.addEventListener("abort", () => {
      clearTimeout(t);
      reject(new DOMException("Aborted", "AbortError"));
    });
  });
}

export const api = {
  getQuota: () => request("/api/quota"),
  getAgentQuotaSettings: () => request("/api/settings/agent-quota"),
  setAgentQuotaSettings: (body) => request("/api/settings/agent-quota", {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  }),
  getSandboxPermissionSets: () => request("/api/settings/sandbox-permission-sets"),
  createSandboxPermissionSet: (body) => request("/api/settings/sandbox-permission-sets", { method: "POST", body: JSON.stringify(body) }),
  updateSandboxPermissionSet: (name, body) => request(`/api/settings/sandbox-permission-sets/${encodeURIComponent(name)}`, { method: "PUT", body: JSON.stringify(body) }),
  deleteSandboxPermissionSet: (name) => request(`/api/settings/sandbox-permission-sets/${encodeURIComponent(name)}`, { method: "DELETE" }),
  listTemplates: (owner) => request(`/api/templates${owner ? `?owner=${encodeURIComponent(owner)}` : ""}`),
  // Image recipes and builds (issue #843).
  listImageRecipes: () => request("/api/images/recipes"),
  getImageRecipe: (name) => request(`/api/images/recipes/${encodeURIComponent(name)}`),
  createImageRecipe: (payload) => request("/api/images/recipes", {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  updateImageRecipe: (name, payload) => request(`/api/images/recipes/${encodeURIComponent(name)}`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  deleteImageRecipe: (name) => request(`/api/images/recipes/${encodeURIComponent(name)}`, { method: "DELETE" }),
  resetImageRecipe: (name) => request(`/api/images/recipes/${encodeURIComponent(name)}/reset`, { method: "POST" }),
  startImageBuild: (name, payload) => request(`/api/images/recipes/${encodeURIComponent(name)}/build`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  listImageBuilds: () => request("/api/images/builds"),
  getImageBuild: (id) => request(`/api/images/builds/${encodeURIComponent(id)}`),
  cancelImageBuild: (id) => request(`/api/images/builds/${encodeURIComponent(id)}/cancel`, { method: "POST" }),
  getAgentImageOverrides: () => request("/api/agent-image-overrides"),
  putAgentImageOverride: (id, payload) => request(`/api/agent-image-overrides/${encodeURIComponent(id)}`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload) }),
  deleteAgentImageOverride: (id) => request(`/api/agent-image-overrides/${encodeURIComponent(id)}`, { method: "DELETE" }),
  getImageBuildTarget: () => request("/api/settings/image-build-target"),
  setImageBuildTarget: (payload) => request("/api/settings/image-build-target", {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  checkImageBuildTarget: () => request("/api/settings/image-build-target/check", { method: "POST" }),
  getHelper: () => request("/api/helper"),
  askHelper: (payload) => request("/api/helper/questions", { method: "POST", body: JSON.stringify(payload) }),
  readHelperQuestion: (id, wait, signal) => request(`/api/helper/questions/${encodeURIComponent(id)}${wait ? `?wait=${encodeURIComponent(wait)}` : ""}`, { signal }),
  cancelHelperQuestion: (id) => request(`/api/helper/questions/${encodeURIComponent(id)}`, { method: "DELETE" }),
  getHelperSettings: () => request("/api/settings/helper"),
  setHelperSettings: (agentId) => request("/api/settings/helper", { method: "PUT", body: JSON.stringify({ agentId }) }),

  getMetricsStatus: () => request("/api/metrics/status"),
  getMetricsSummary: () => request("/api/metrics/summary"),
  getInstanceMetrics: (id, range) => request(`/api/instances/${encodeURIComponent(id)}/metrics?range=${encodeURIComponent(range)}`),
  listInstances: (params) => {
    const qs = new URLSearchParams(params).toString();
    return request(`/api/instances${qs ? "?" + qs : ""}`);
  },
  getInstance: (id) => request(`/api/instances/${encodeURIComponent(id)}`),
  getInstanceAccessKeyMetadata: (id) => request(`/api/instances/${encodeURIComponent(id)}/agenthive-access/key`),
  getInstanceNetwork: (id) => request(`/api/instances/${encodeURIComponent(id)}/network`),
  // access: { egressPresets, egressProxy, noProxy }, each one optional.
  previewInstanceNetwork: (id, access) => request(`/api/instances/${encodeURIComponent(id)}/network/preview`, {
    method: "POST", body: JSON.stringify(access),
  }),
  previewNetworkPolicySettings: (payload) => request("/api/settings/network-policy/preview", {
    method: "POST", body: JSON.stringify(payload),
  }),
  saveNetworkSettings: (payload) => request("/api/settings/network", {
    method: "PUT", body: JSON.stringify(payload),
  }),
  rotateInstanceAccessKey: (id) => request(`/api/instances/${encodeURIComponent(id)}/agenthive-access/rotate`, { method: "POST" }),
  // Create/Update/Delete return 202 Accepted with the instance and a
  // requestId as soon as the change is saved (issue #147); the controller
  // applies it in the background. This polls until it's done: resolves to
  // the instance, or throws its applyError (err.instance is the instance;
  // AgentHive keeps retrying). Pass an AbortSignal to stop waiting -- the
  // change still gets applied.
  waitForRequest: async (id, requestId, { signal, intervalMs = 1000, onProgress } = {}) => {
    for (;;) {
      if (signal?.aborted) throw new DOMException("Aborted", "AbortError");
      const inst = await request(`/api/instances/${encodeURIComponent(id)}`);
      onProgress?.(inst);
      if (inst.observedRequestId === requestId) {
        if (inst.applyError) {
          const err = new Error(inst.applyError);
          err.instance = inst;
          throw err;
        }
        return inst;
      }
      await sleep(intervalMs, signal);
    }
  },
  createInstanceBackup: (id, payload) => request(`/api/instances/${encodeURIComponent(id)}/backups`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  createInstance: (payload) =>
    request("/api/instances", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  // Read-only pre-flight for Create -- name taken, an invalid clone plan,
  // etc. -- so InstanceDialog can await just
  // this (fast) before closing itself, leaving the real Create to still
  // run in the background afterward. Resolves to null on 204, throws the
  // same way createInstance does otherwise.
  checkCreateInstance: (payload) =>
    request("/api/instances/check", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  checkUpdateInstance: (id, payload) =>
    request(`/api/instances/${encodeURIComponent(id)}/check`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  updateInstance: (id, payload) =>
    request(`/api/instances/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  setDeletionProtection: (id, enabled) =>
    request(`/api/instances/${encodeURIComponent(id)}/deletion-protection`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled }),
    }),
  // 202: the instance shows as Deleting until the controller's teardown
  // finishes and it drops out of the list.
  deleteInstance: (id) =>
    request(`/api/instances/${encodeURIComponent(id)}?confirm=true`, { method: "DELETE", headers: { "Content-Type": "application/json" } }),
  getInstancePasswords: (id) => request(`/api/instances/${encodeURIComponent(id)}/password`),
  // Live pods, containers, volumes and events behind the Status tab (#42).
  getInstanceDetails: (id) => request(`/api/instances/${encodeURIComponent(id)}/details`),
  // Rolls the instance's pods so they pick up edits that didn't restart
  // them on save -- the "Restart pending" badge (issue #48).
  restartInstance: (id) => request(`/api/instances/${encodeURIComponent(id)}/restart`, { method: "POST", headers: { "Content-Type": "application/json" } }),
  resetBuildCache: (id) => request(`/api/instances/${encodeURIComponent(id)}/buildkit/reset-cache?confirm=true`, { method: "POST", headers: { "Content-Type": "application/json" } }),
  // Restarts only the agent web process without replacing the pod (#1018).
  // Throws on 409 with { code: "processRestartUnavailable", reason: … }.
  restartAgentProcess: (id) => request(`/api/instances/${encodeURIComponent(id)}/restart-process`, { method: "POST", headers: { "Content-Type": "application/json" } }),
  rerunInstance: (id, payload) => request(`/api/instances/${encodeURIComponent(id)}/rerun`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  }),
  getWorkspace: (id) => request(`/api/instances/${encodeURIComponent(id)}/workspace`),
  openWorkspace: (id) => request(`/api/instances/${encodeURIComponent(id)}/workspace`, { method: "POST" }),
  closeWorkspace: (id) => request(`/api/instances/${encodeURIComponent(id)}/workspace`, { method: "DELETE" }),
  // Admin owners overview and bulk move (issue #275). rekeyOwner resolves
  // with { status, body } instead of throwing on 409, so the caller can
  // show which names clash.
  listOwners: () => request("/api/owners"),
  rekeyOwner: async (from, to, dryRun) => {
    const res = await fetch("/api/owners/rekey", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ from, to, dryRun }),
    });
    const body = await res.json().catch(() => ({}));
    if (!res.ok && res.status !== 409) {
      const err = new Error(body.error || `${res.status} ${res.statusText}`);
      err.status = res.status;
      throw err;
    }
    return { status: res.status, body };
  },
  transferOwner: (id, owner) =>
    request(`/api/instances/${encodeURIComponent(id)}/owner`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ owner }),
    }),

  // Save a running Claude/Codex instance's config (login + session
  // history) onto AgentHive's own saved-configs PVC -- see issue #3.
  // savedConfigName defaults (server-side) to the instance's own name
  // when omitted.
  saveInstanceConfig: (id, savedConfigName) =>
    request(`/api/instances/${encodeURIComponent(id)}/save-config`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name: savedConfigName || "" }),
    }),
  listSavedConfigs: () => request("/api/saved-configs"),
  deleteSavedConfig: (id) => request(`/api/saved-configs/${encodeURIComponent(id)}`, { method: "DELETE", headers: { "Content-Type": "application/json" } }),
  // "Access files" on a saved config (issue #25). Start opens (or
  // reattaches to) the session; the terminal itself is the
  // .../edit-session/shell WebSocket (ExecTerminal). None of these return
  // file contents. saveAs, if given, saves as a new saved config instead
  // of overwriting this one. Both save and discard end the session.
  startConfigEditSession: (id) =>
    request(`/api/saved-configs/${encodeURIComponent(id)}/edit-session`, { method: "POST", headers: { "Content-Type": "application/json" } }),
  saveConfigEditSession: (id, saveAs) =>
    request(`/api/saved-configs/${encodeURIComponent(id)}/edit-session/save`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ saveAs: saveAs || "" }),
    }),
  discardConfigEditSession: (id) =>
    request(`/api/saved-configs/${encodeURIComponent(id)}/edit-session`, { method: "DELETE", headers: { "Content-Type": "application/json" } }),

  // Saved repositories (Repositories page, issue #22) -- SSH URLs only,
  // no secrets; keys stay in Credentials.
  listRepositories: () => request("/api/repositories"),
  createRepository: (payload) =>
    request("/api/repositories", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  updateRepository: (id, payload) =>
    request(`/api/repositories/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  deleteRepository: (id) => request(`/api/repositories/${encodeURIComponent(id)}`, { method: "DELETE", headers: { "Content-Type": "application/json" } }),

  listCredentials: (options = {}) => {
    const params = new URLSearchParams();
    if (options.attachable) params.set("attachable", "true");
    if (options.pullCandidates) params.set("pullCandidates", "true");
    const query = params.toString();
    return request(`/api/credentials${query ? `?${query}` : ""}`);
  },
  listTemplates: (params = {}) => {
    const qs = new URLSearchParams(params).toString();
    return request(`/api/templates${qs ? `?${qs}` : ""}`);
  },
  createTemplate: (payload) => request("/api/templates", {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  saveInstanceAsTemplate: (id, payload) => request(`/api/instances/${encodeURIComponent(id)}/save-as-template`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  updateTemplate: (id, payload) => request(`/api/templates/${encodeURIComponent(id)}`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  deleteTemplate: (id) => request(`/api/templates/${encodeURIComponent(id)}`, { method: "DELETE" }),
  resetTemplate: (id) => request(`/api/templates/${encodeURIComponent(id)}/reset`, { method: "POST" }),
  setTemplateHidden: (id, hidden) => request(`/api/templates/${encodeURIComponent(id)}/hidden`, { method: "PUT", body: JSON.stringify({ hidden }) }),
  listPullCandidateCredentials: () => request("/api/credentials?kind=registry&pullCandidates=true"),
  createCredential: (payload) =>
    request("/api/credentials", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  updateCredential: (id, payload) => request(`/api/credentials/${encodeURIComponent(id)}`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  deleteCredential: (id) => request(`/api/credentials/${encodeURIComponent(id)}`, { method: "DELETE", headers: { "Content-Type": "application/json" } }),
  setCredentialShared: (id, shared) =>
    request(`/api/credentials/${encodeURIComponent(id)}/shared`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ shared }),
    }),
  setRepositoryShared: (id, shared) =>
    request(`/api/repositories/${encodeURIComponent(id)}/shared`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ shared }),
    }),

  // No PUT counterpart -- this isn't a fleet-wide setting, just what the
  // create/edit-instance form's RuntimeClass dropdown lists (see
  // ListRuntimeClasses in agent_settings.go).
  listRuntimeClasses: () => request("/api/runtime-classes").then((r) => r.runtimeClasses || []),

  getAgentDefaults: () => request("/api/agent-defaults"),
  getAgentDefinitions: () => request("/api/agent-definitions"),
  setAgentDefaults: (payload) =>
    request("/api/agent-defaults", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),

  getAgentResourceDefaults: () => request("/api/agent-resource-defaults"),
  setAgentResourceDefaults: (payload) =>
    request("/api/agent-resource-defaults", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),

  getStorageClassSettings: () => request("/api/settings/storage-class"),
  getStorageDefaults: () => request("/api/storage-defaults"),
  setStorageDefaults: (settings) => request("/api/storage-defaults", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(settings) }),
  setStorageClassSettings: (storageClassName) =>
    request("/api/settings/storage-class", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ storageClassName }),
    }),

  getNodeSchedulingSettings: () => request("/api/settings/node-scheduling"),
  setNodeSchedulingSettings: (allowNodeScheduling) =>
    request("/api/settings/node-scheduling", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ allowNodeScheduling }),
    }),
  getCustomPodLabelsSettings: () => request("/api/settings/custom-pod-labels"),
  setCustomPodLabelsSettings: (allowCustomPodLabels) =>
    request("/api/settings/custom-pod-labels", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ allowCustomPodLabels }),
    }),

  getRoutingSettings: () => request("/api/settings/routing"),
  setRoutingSettings: (settings) =>
    request("/api/settings/routing", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(settings),
    }),
  getDomainSettings: () => request("/api/settings/domain"),
  setDomainSettings: (domain, exposeByDefault, surfaceAuthDefault) =>
    request("/api/settings/domain", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ domain, exposeByDefault, surfaceAuthDefault }),
    }),


  getLLMEndpoints: () => request("/api/settings/llm-endpoints"),
  setLLMEndpoints: (payload) =>
    request("/api/settings/llm-endpoints", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),

  getHarnessToolImages: () => request("/api/settings/harness-tool-images"),

  // getHarnessToolImagesWithETag returns the catalog and its ETag header.
  // Used by the Toolbox table for conflict detection (issue #1355).
  getHarnessToolImagesWithETag: async () => {
    const res = await requestResponse("/api/settings/harness-tool-images");
    const body = res.status === 204 ? null : (res.headers.get("content-length") === "0" ? null : JSON.parse(await res.text()));
    return { images: body, etag: res.headers.get("etag") || "" };
  },

  // setHarnessToolImagesWithETag saves the catalog with If-Match and returns
  // the new ETag from the response. Used by the Toolbox table (issue #1355).
  setHarnessToolImagesWithETag: async (payload, etag) => {
    const headers = { "Content-Type": "application/json" };
    if (etag) headers["If-Match"] = etag;
    const res = await requestResponse("/api/settings/harness-tool-images", {
      method: "PUT",
      headers,
      body: JSON.stringify(payload),
    });
    const body = res.status === 204 ? null : (res.headers.get("content-length") === "0" ? null : JSON.parse(await res.text()));
    return { images: body, etag: res.headers.get("etag") || "" };
  },

  setHarnessToolImages: (payload) =>
    request("/api/settings/harness-tool-images", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),

  getCapabilityNamespaceDefaults: () => request("/api/settings/capability-namespace-defaults"),
  getNetworkPolicySettings: () => request("/api/settings/network-policy"),
  getAgentEgressSettings: () => request("/api/settings/agent-egress"),
  setNetworkPolicySettings: (payload) => request("/api/settings/network-policy", {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  listEgressPresets: () => request("/api/egress-presets"),
  checkEgressProxy: (body) => request("/api/egress-proxy/check", {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  }),
  createEgressPreset: (payload) => request("/api/egress-presets", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload) }),
  updateEgressPreset: (name, payload) => request(`/api/egress-presets/${encodeURIComponent(name)}`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload) }),
  deleteEgressPreset: (name) => request(`/api/egress-presets/${encodeURIComponent(name)}`, { method: "DELETE" }),
  resetEgressPreset: (name) => request(`/api/egress-presets/${encodeURIComponent(name)}/reset`, { method: "POST" }),
  setCapabilityNamespaceDefaults: (payload) =>
    request("/api/settings/capability-namespace-defaults", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),

  getHarnessRuntimeImage: () => request("/api/settings/harness-runtime-image"),
  setHarnessRuntimeImage: (payload) =>
    request("/api/settings/harness-runtime-image", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),

  getBuildkitIsolation: () => request("/api/capabilities/buildkit/isolation"),

  getCapabilities: () => request("/api/capabilities"),
  getAdminAgentDefinitions: () => request("/api/agent-definitions/admin"),
  getAgentDefinition: (id) => request(`/api/agent-definitions/${encodeURIComponent(id)}`),
  createAgentDefinition: (definition) => request("/api/agent-definitions", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(definition) }),
  updateAgentDefinition: (id, spec) => request(`/api/agent-definitions/${encodeURIComponent(id)}`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(spec) }),
  deleteAgentDefinition: (id) => request(`/api/agent-definitions/${encodeURIComponent(id)}`, { method: "DELETE" }),
  validateAgentDefinition: (definition) => request("/api/agent-definitions/validate", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(definition) }),
  resetAgentDefinition: (id) => request(`/api/agent-definitions/${encodeURIComponent(id)}/reset`, { method: "POST" }),
  getCapability: (id) => request(`/api/capabilities/${encodeURIComponent(id)}`),
  putCapabilityDefinition: (id, payload) =>
    request(`/api/capabilities/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  validateCapabilityDefinition: (id, payload) =>
    request(`/api/capabilities/${encodeURIComponent(id)}/validate`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  getCapabilityFleetSettings: (id) => request(`/api/capabilities/${encodeURIComponent(id)}/fleet-settings`),
  setCapabilityFleetSettings: (id, payload) =>
    request(`/api/capabilities/${encodeURIComponent(id)}/fleet-settings`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  getCapabilityDefinition: (id) => request(`/api/capabilities/${encodeURIComponent(id)}/definition`),
  resetCapabilityDefinition: (id) =>
    request(`/api/capabilities/${encodeURIComponent(id)}/reset`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    }),
  setCapabilitySkill: (id, content) =>
    request(`/api/capabilities/${encodeURIComponent(id)}/skill`, {
      method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ content }),
    }),
  revertCapabilitySkill: (id) => request(`/api/capabilities/${encodeURIComponent(id)}/skill`, { method: "DELETE" }),

  getHarnessCapabilityLabels: async () => {
    const capabilities = await request("/api/capabilities");
    const keys = { toolbox: "toolboxLabel", terminal: "terminalLabel", browser: "browserLabel", buildkit: "buildkitLabel", registry: "registryLabel", "code-server": "codeServerLabel", "k8s-sandbox": "k8sSandboxLabel" };
    return Object.fromEntries(capabilities.map((cap) => [keys[cap.id], cap.hiveLabel]).filter(([key]) => key));
  },
  setHarnessCapabilityLabels: async (payload) => {
    const keys = { toolbox: "toolboxLabel", terminal: "terminalLabel", browser: "browserLabel", buildkit: "buildkitLabel", registry: "registryLabel", "code-server": "codeServerLabel", "k8s-sandbox": "k8sSandboxLabel" };
    const capabilities = Object.entries(keys);
    const saved = await Promise.all(capabilities.map(async ([id, key]) => {
      const result = await request(`/api/capabilities/${encodeURIComponent(id)}/fleet-settings`, {
        method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ values: { label: payload[key] ?? "" } }),
      });
      return [key, result.values.label];
    }));
    return Object.fromEntries(saved);
  },

  getUserFieldGatingSettings: () => request("/api/settings/user-field-gating"),
  setUserFieldGatingSettings: (payload) =>
    request("/api/settings/user-field-gating", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),

  listAPIKeys: () => request("/api/auth/keys"),
  createAPIKey: (payload) =>
    request("/api/auth/keys", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  revokeAPIKey: (id) => request(`/api/auth/keys/${encodeURIComponent(id)}`, { method: "DELETE" }),
  getAPIKeyExpirySettings: () => request("/api/settings/api-key-expiry"),
  getInternalTLSStatus: () => request("/api/settings/internal-tls-status"),
  rotateInternalTLSCA: () => request("/api/settings/internal-tls/rotate", { method: "POST" }),
  retireInternalTLSCA: () => request("/api/settings/internal-tls/retire", { method: "POST" }),
  setAPIKeyExpirySettings: (payload) =>
    request("/api/settings/api-key-expiry", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),

  // Auth endpoints (auth.mode=local, issue #224)
  login: (username, password) =>
    request("/api/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ username, password }),
    }).then(() => { _authState.loggedIn = true; }),
  logout: () =>
    request("/api/auth/logout", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    }).then((result) => {
      _authState.loggedIn = false;
      try {
        for (let i = sessionStorage.length - 1; i >= 0; i -= 1) {
          const key = sessionStorage.key(i);
          if (key?.startsWith("agenthive.askHelper.")) sessionStorage.removeItem(key);
        }
      } catch { /* Signing out must work when browser storage is disabled. */ }
      return result;
    }),
  getMe: () => request("/api/auth/me"),
  getAuthConfig: () => request("/api/auth/config"),
  // Deliberately not request(): the version label is cosmetic, so a
  // failure (or a 401 from a proxy in front of /api/) must never touch
  // the auth state or surface as an error. Resolves to "" on any failure.
  getVersion: () =>
    fetch("/api/version")
      .then((res) => (res.ok ? res.json() : {}))
      .then((body) => (typeof body.version === "string" ? body.version : ""))
      .catch(() => ""),

  // Custom skills library (Harness -> Skills tab, issue #27)
  listCustomSkills: () => request("/api/custom-skills"),
  createCustomSkill: (payload) =>
    request("/api/custom-skills", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  getCustomSkill: (name) => request(`/api/custom-skills/${encodeURIComponent(name)}`),
  updateCustomSkill: (name, payload) =>
    request(`/api/custom-skills/${encodeURIComponent(name)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  deleteCustomSkill: (name) => request(`/api/custom-skills/${encodeURIComponent(name)}`, { method: "DELETE", headers: { "Content-Type": "application/json" } }),

  // Agent update endpoints (issue #240) — re-render with current chart/settings
  triggerInstanceUpdate: (id, restart) =>
    request(`/api/instances/${encodeURIComponent(id)}/update${restart ? "?restart=true" : ""}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    }),
  getSkillsOutdated: (id) =>
    request(`/api/instances/${encodeURIComponent(id)}/skills/outdated`),
  triggerUpdateAll: (restart, skipOpencodeV1ToV2 = false) => {
    const params = new URLSearchParams();
    if (restart) params.set("restart", "true");
    if (skipOpencodeV1ToV2) params.set("skipOpencodeV1ToV2", "true");
    const query = params.toString();
    return request(`/api/instances/update-all${query ? `?${query}` : ""}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    });
  },
  moveToolboxImage: (payload) =>
    request("/api/instances/move-toolbox-image", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  stopInstance: (id) =>
    request(`/api/instances/${encodeURIComponent(id)}/stop`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    }),
  startInstance: (id) =>
    request(`/api/instances/${encodeURIComponent(id)}/start`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
    }),
  getStopPreview: (id) =>
    request(`/api/instances/${encodeURIComponent(id)}/stop-preview`),

  // Task API (issue #406) — persistent-agent detached tasks.
  listTasks: (id) => request(`/api/instances/${encodeURIComponent(id)}/tasks`),
  startTask: (id, payload) =>
    request(`/api/instances/${encodeURIComponent(id)}/tasks`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  getTask: (id, taskId) => request(`/api/instances/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}`),
  getTaskHandoff: (id, taskId) => request(`/api/instances/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}/handoff`),
  getTaskModeHandoff: (id, run) => request(`/api/instances/${encodeURIComponent(id)}/handoff${run ? `?run=${encodeURIComponent(run)}` : ""}`),
  listTaskModeHandoffs: (id) => request(`/api/instances/${encodeURIComponent(id)}/handoffs`),
  getTaskOutput: (id, taskId) => requestText(`/api/instances/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}/output`),
  getTaskLogs: (id, taskId) => requestText(`/api/instances/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}/logs`),
  // Stream live logs via SSE-style polling. Returns an async iterator
  // that yields { lines: string } objects. Pass an AbortSignal to stop.
  streamTaskLogs: async function* (id, taskId, { signal } = {}) {
    let attempt = 0;
    for (;;) {
      if (signal?.aborted) throw new DOMException("Aborted", "AbortError");
      let res;
      try {
        res = await fetch(`/api/instances/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}/logs?follow=true`, {
          signal,
        });
      } catch (err) {
        if (signal?.aborted) throw new DOMException("Aborted", "AbortError");
        await sleep([1000, 2000, 5000][Math.min(attempt++, 2)], signal);
        continue;
      }
      if (!res.ok) {
        const body = await res.json().catch(() => ({}));
        const err = new Error(body.error || `${res.status} ${res.statusText}`);
        err.status = res.status;
        throw err;
      }
      yield { lines: "", replace: true };
      // Read until the server closes (follow mode). Each response replays
      // the current complete log, replacing rather than duplicating it.
      const reader = res.body?.getReader();
      if (!reader) break;
      const decoder = new TextDecoder();
      let buffer = "";
      try {
        for (;;) {
          const { done, value } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          const { complete, remainder } = splitStreamChunks(buffer);
          buffer = remainder;
          if (complete.length > 0) {
            yield { lines: complete.join("\n") + "\n" };
          }
        }
        // Flush any incomplete tail left in the buffer.
        if (buffer.length > 0) {
          yield { lines: buffer };
        }
      } finally {
        reader.releaseLock();
      }
      // Server closed the stream — task may be done. Back off before reconnecting.
      await sleep([1000, 2000, 5000][Math.min(attempt++, 2)], signal);
    }
  },
  cancelTask: (id, taskId) =>
    request(`/api/instances/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}`, { method: "DELETE", headers: { "Content-Type": "application/json" } }),
  getTaskHandoffSettings: () => request("/api/settings/task-handoff"),
  setTaskHandoffSettings: (maxBytes) => request("/api/settings/task-handoff", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ maxBytes }),
  }),

  // Webhooks (issue #968)
  listWebhooks: () => request("/api/webhooks"),
  getWebhook: (id) => request(`/api/webhooks/${encodeURIComponent(id)}`),
  createWebhook: (payload) => request("/api/webhooks", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  }),
  updateWebhook: (id, payload) => request(`/api/webhooks/${encodeURIComponent(id)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  }),
  deleteWebhook: (id) => request(`/api/webhooks/${encodeURIComponent(id)}`, { method: "DELETE" }),
  rotateWebhookSecret: (id, payload) => request(`/api/webhooks/${encodeURIComponent(id)}/rotate-secret`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  }),
  testWebhook: (id, payload) => request(`/api/webhooks/${encodeURIComponent(id)}/test`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  }),
  previewWebhook: (payload) => request("/api/webhooks/preview", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  }),

  // Control-plane backup & restore (#996)
  getBackupOptions: () => request("/api/backups/options"),
  createControlPlaneBackup: (payload) =>
    request("/api/backups", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  uploadRestore: async (data) => {
    const res = await fetch("/api/restores", {
      method: "POST",
      headers: { "Content-Type": "application/octet-stream" },
      body: data,
    });
    if (!res.ok) {
      const body = await res.json().catch(() => ({}));
      const err = new Error(body.error || `${res.status} ${res.statusText}`);
      err.status = res.status;
      throw err;
    }
    return res.json().catch(() => ({}));
  },
  previewRestore: (id, payload) =>
    request(`/api/restores/${encodeURIComponent(id)}/preview`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  applyRestore: (id, payload) =>
    request(`/api/restores/${encodeURIComponent(id)}/apply`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  getRestoreStatusCurrent: () => request("/api/restores/current"),
  discardRestoreUpload: (id) => request(`/api/restores/${encodeURIComponent(id)}`, { method: "DELETE" }),
  deleteRestoreCurrent: () => request("/api/restores/current", { method: "DELETE", headers: { "Content-Type": "application/json" } }),
  // Lightweight status for every signed-in user (banner).
  getRestoreStatus: () => request("/api/restore-status"),

  // Chat (issue #1334 part C)
  getChatStatus: () => request("/api/chat"),
  getChatQuestions: (params = {}) => {
    const qs = new URLSearchParams();
    if (params.agent) qs.set("agent", params.agent);
    if (params.status) qs.set("status", params.status);
    if (params.before) qs.set("before", params.before);
    if (params.limit) qs.set("limit", params.limit);
    const query = qs.toString();
    return request(`/api/chat/questions${query ? `?${query}` : ""}`);
  },
  getChatQuestion: (id) => request(`/api/chat/questions/${encodeURIComponent(id)}`),
  dismissChatQuestion: (id) => request(`/api/chat/questions/${encodeURIComponent(id)}`, { method: "DELETE" }),
  answerChatQuestion: (id, text) => request(`/api/chat/questions/${encodeURIComponent(id)}/answer`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text }),
  }),
  redeliverChatQuestion: (id) => request(`/api/chat/questions/${encodeURIComponent(id)}/redeliver`, {
    method: "POST",
  }),

  // Conversations (issue #1365 part B)
  getChatThreads: (params = {}) => {
    const qs = new URLSearchParams();
    if (params.agent) qs.set("agent", params.agent);
    if (params.team) qs.set("team", params.team);
    if (params.before) qs.set("before", params.before);
    if (params.limit) qs.set("limit", params.limit);
    const query = qs.toString();
    return request(`/api/chat/threads${query ? `?${query}` : ""}`);
  },
  createChatConversation: (payload) => request("/api/chat/conversations", {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  getChatConversation: (id, params = {}) => {
    const qs = new URLSearchParams();
    if (params.before) qs.set("before", params.before);
    if (params.limit) qs.set("limit", params.limit);
    const query = qs.toString();
    return request(`/api/chat/conversations/${encodeURIComponent(id)}${query ? `?${query}` : ""}`);
  },
  deleteChatConversation: (id) => request(`/api/chat/conversations/${encodeURIComponent(id)}`, { method: "DELETE" }),
  sendChatMessage: (conversationId, text) => request(`/api/chat/conversations/${encodeURIComponent(conversationId)}/messages`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text }),
  }),
  deleteChatMessage: (id) => request(`/api/chat/messages/${encodeURIComponent(id)}`, { method: "DELETE" }),
  resendChatMessage: (id) => request(`/api/chat/messages/${encodeURIComponent(id)}/resend`, { method: "POST" }),
  getChatRunOutput: (runId) => request(`/api/chat/runs/${encodeURIComponent(runId)}/output`),
  stopChatRun: (runId) => request(`/api/chat/runs/${encodeURIComponent(runId)}/stop`, { method: "POST" }),

  // Pause, continue, stop a conversation between two agents (#1336 part E)
  pauseChatConversation: (id) => request(`/api/chat/conversations/${encodeURIComponent(id)}/pause`, { method: "POST" }),
  continueChatConversation: (id) => request(`/api/chat/conversations/${encodeURIComponent(id)}/continue`, { method: "POST" }),
  stopChatConversation: (id) => request(`/api/chat/conversations/${encodeURIComponent(id)}/stop`, { method: "POST" }),

  getChatSettings: () => request("/api/settings/chat"),
  setChatSettings: (payload) => request("/api/settings/chat", {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),

  // Telegram for Chat (#1335)
  getChatChannels: () => request("/api/chat/channels"),
  createTelegramLinkCode: () => request("/api/chat/channels/telegram/link", { method: "POST" }),
  deleteTelegramLink: () => request("/api/chat/channels/telegram", { method: "DELETE" }),

  // The install's bot, admins only. The token is write-only.
  getTelegramSettings: () => request("/api/settings/chat/telegram"),
  setTelegramSettings: (payload) => request("/api/settings/chat/telegram", {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  deleteTelegramSettings: () => request("/api/settings/chat/telegram", { method: "DELETE" }),

  // Teams (issue #1336)
  listTeams: () => request("/api/teams"),
  getTeam: (id) => request(`/api/teams/${encodeURIComponent(id)}`),
  createTeam: (payload) => request("/api/teams", {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  updateTeam: (id, payload) => request(`/api/teams/${encodeURIComponent(id)}`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload),
  }),
  deleteTeam: (id) => request(`/api/teams/${encodeURIComponent(id)}`, { method: "DELETE" }),
  getTeamCandidates: () => request("/api/teams/candidates"),
};
