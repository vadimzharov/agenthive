const PARAMETER_FIELDS = ["taskInstructions", "repos", "tags"];
const FORBIDDEN_KEYS = /^(serverPassword|password|host|ingressHost|codeServerHost|browserHost|terminalHost|sshCredentialName|envCredentialNames|fileCredentialNames|dockerConfigCredentialNames|registryCredentialNames|restoreConfigFrom)$/i;

function clean(value, topLevel = false, shared = false) {
  if (Array.isArray(value)) return value.map((child) => clean(child, false, shared));
  if (!value || typeof value !== "object") return value;
  return Object.fromEntries(Object.entries(value).filter(([key]) => !(topLevel && key === "name") && !FORBIDDEN_KEYS.test(key) && !(shared && key === "restoreConfigFromId")).map(([key, child]) => [key, clean(child, false, shared)]));
}

export function templateParametersFromModes(modes = {}) {
  return PARAMETER_FIELDS.flatMap((field) => {
    const definition = modes[field] || {};
    if (!definition.mode || definition.mode === "fixed") return [];
    const parameter = { field, required: definition.mode === "required" };
    if (field === "repos" && definition.allowedMode !== "any") {
      const allowed = (definition.allowed || []).filter((repo) => repo.url?.trim()).map(({ url, branch }) => ({ url: url.trim(), ...(branch?.trim() ? { branch: branch.trim() } : {}) }));
      if (allowed.length) parameter.allowed = allowed;
    }
    return [parameter];
  });
}

// Build exactly the CRUD API body. Secrets and per-agent overrides never enter a template.
export function buildTemplatePayload({ name, description = "", shared = false, instance = {}, modes = {}, parameters }) {
  const payloadInstance = clean({ ...instance }, true, shared);
  return {
    name: name.trim(),
    description: description.trim(),
    shared: shared === true,
    instance: payloadInstance,
    parameters: parameters || templateParametersFromModes(modes),
  };
}
