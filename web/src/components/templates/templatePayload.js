const PARAMETER_FIELDS = ["taskInstructions", "repos", "tags"];
const FORBIDDEN_KEYS = /^(serverPassword|password|host|ingressHost|codeServerHost|browserHost|terminalHost|sshCredentialName|envCredentialNames|fileCredentialNames|dockerConfigCredentialNames|registryCredentialNames|restoreConfigFrom)$/i;

function clean(value, topLevel = false, shared = false) {
  if (Array.isArray(value)) return value.map((child) => clean(child, false, shared));
  if (!value || typeof value !== "object") return value;
  return Object.fromEntries(Object.entries(value).filter(([key]) => !(topLevel && (key === "name" || key === "labels")) && !FORBIDDEN_KEYS.test(key) && !(shared && key === "restoreConfigFromId")).map(([key, child]) => [key, clean(child, false, shared)]));
}

export function templateParametersFromModes(modes = {}, repoRows = [], { credentialNeeds = [], gatewayOpen = false } = {}) {
  const fields = PARAMETER_FIELDS.flatMap((field) => {
    const definition = modes[field] || {};
    if (!definition.mode || definition.mode === "fixed") return [];
    const parameter = { field, required: definition.mode === "required" };
    if (field === "repos" && definition.allowedMode !== "any") {
      const allowed = (repoRows.length ? repoRows : definition.allowed || []).filter((repo) => repo.url?.trim()).map(({ url, branch, ref }) => ({ url: url.trim(), ...((branch || ref)?.trim() ? { branch: (branch || ref).trim() } : {}) }));
      if (allowed.length) parameter.allowed = allowed;
    }
    return [parameter];
  });
  if (credentialNeeds.length) fields.push({ field: "credentials", needs: credentialNeeds.map((need) => { const keys = Array.isArray(need.anyKeys) ? need.anyKeys : (need.anyKeys || "").split(",").map((key) => key.trim()).filter(Boolean); return { id: (need.id || "").trim(), label: (need.label || "").trim(), kind: need.kind, ...(need.kind === "env" ? { anyKeys: keys } : {}), ...(need.kind === "file" ? { envVar: (need.envVar || "").trim() } : {}), ...(need.required ? { required: true } : {}), ...(need.help?.trim() ? { help: need.help.trim() } : {}) }; }) });
  if (gatewayOpen) fields.push({ field: "llmGateway" });
  return fields;
}

// Build exactly the CRUD API body. Secrets and per-agent overrides never enter a template.
export function buildTemplatePayload({ name, description = "", shared = false, instance = {}, modes = {}, repoRows = [], credentialNeeds = [], gatewayOpen = false, parameters }) {
  const payloadInstance = clean({ ...instance }, true, shared);
  // workspaceVolume: "" means not chosen and stays unset, so webhook-
  // triggered tasks default to a temporary workspace; "persistent" (Keep
  // chosen) is stored explicitly. Only task templates carry it: the API
  // rejects the field for persistent agents.
  if (!payloadInstance.workspaceVolume || payloadInstance.mode !== "task") {
    delete payloadInstance.workspaceVolume;
  }
  // keepHomeFolders only for task templates: persistent agents keep it,
  // task agents don't use it (the field is not sent for task agents).
  if (payloadInstance.mode === "task") {
    delete payloadInstance.keepHomeFolders;
  }
  return {
    name: name.trim(),
    description: description.trim(),
    shared: shared === true,
    instance: payloadInstance,
    parameters: parameters || templateParametersFromModes(modes, repoRows, { credentialNeeds, gatewayOpen }),
  };
}

// Store a toolbox catalog entry by name so a later deploy resolves the current image.
export function templateInstanceWithToolboxName(instance = {}, imageEntry = null) {
  const copy = structuredClone(instance);
  if (!copy.capabilities?.toolbox) return copy;
  if (typeof imageEntry === "string" && imageEntry) imageEntry = { name: imageEntry };
  if (imageEntry?.isDefault) {
    delete copy.capabilities.toolbox.image;
    delete copy.toolsImageRepository;
    delete copy.toolsImageTag;
  } else if (imageEntry?.name) {
    copy.capabilities.toolbox.image = imageEntry.name;
    delete copy.toolsImageRepository;
    delete copy.toolsImageTag;
  }
  return copy;
}
