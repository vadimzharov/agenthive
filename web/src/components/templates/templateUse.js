export function templateUseReason(template, { user, gatingSettings, toolboxImages = [] } = {}) {
  if (!template) return "Pick a template first.";
  const spec = template.instance || {};
  const unavailable = [];
  if (template.builtIn && spec.capabilities?.toolbox?.image && !toolboxImages.some((image) => image.name === spec.capabilities.toolbox.image)) unavailable.push(`toolbox image “${spec.capabilities.toolbox.image}”`);
  if (spec.capabilities?.["agenthive-access"] && (user?.mode === "none" || gatingSettings?.authMode === "none")) unavailable.push("sign-in");
  if (unavailable.length) return `This template cannot be used because ${unavailable.join(" and ")} is unavailable.`;
  if (user?.role === "admin") return "";
  const fields = [];
  const caps = spec.capabilities || {};
  if (caps.buildkit && gatingSettings?.allowBuildkit !== true) fields.push("BuildKit");
  if (caps["k8s-sandbox"] && gatingSettings?.allowK8sSandbox !== true) fields.push("Kubernetes sandbox");
  if (caps["k8s-awareness"] && gatingSettings?.allowK8sAwareness === false) fields.push("Kubernetes awareness");
  const runtimeClass = spec.runtimeClassName || spec.runtimeClass;
  if (runtimeClass && gatingSettings?.allowedRuntimeClasses &&
      !gatingSettings.allowedRuntimeClasses.includes(runtimeClass) &&
      runtimeClass !== gatingSettings.defaultRuntimeClass) fields.push("runtime class");
  return fields.length ? `This template uses ${fields.join(" and ")}, which your settings don't allow.` : "";
}

export function groupAndSearchTemplates(templates = [], search = "") {
  const q = search.trim().toLocaleLowerCase();
  const matches = templates.filter((t) => !t.hidden && (!q || `${t.name || ""} ${t.description || ""} ${t.instance?.agentType || ""} ${t.instance?.mode || ""}`.toLocaleLowerCase().includes(q)));
  return {
    builtIn: matches.filter((t) => t.builtIn),
    mine: matches.filter((t) => !t.builtIn && !t.shared),
    shared: matches.filter((t) => !t.builtIn && t.shared),
  };
}

export function initialTemplateParameters(template) {
  const values = {};
  if (template?.parameters?.some((parameter) => parameter.field === "taskInstructions") && template.instance?.taskInstructions) {
    values.taskInstructions = template.instance.taskInstructions;
  }
  return values;
}

export function buildTemplateDeployBody(template, name, values = {}) {
  const parameters = {};
  for (const definition of template?.parameters || []) {
    const field = definition.field;
    const value = values[field];
    if (value == null || value === "" || (Array.isArray(value) && value.length === 0)) continue;
    if (field === "repos") {
      const allowed = definition.allowed || [];
      const repo = typeof value === "string" ? { url: value } : value;
      if (allowed.length && repo.url) {
          const match = allowed.find((item) => item.url === repo.url);
          parameters.repos = [{ url: repo.url, ...(match?.branch ? { ref: match.branch } : {}) }];
        } else if (repo.url) {
          parameters.repos = [{ url: repo.url, ...(repo.ref ? { ref: repo.ref } : {}) }];
        }
    } else if (field === "tags") {
      parameters.tags = Array.isArray(value) ? value : value.split(",").map((tag) => tag.trim()).filter(Boolean);
    } else if (field === "credentials") {
      parameters.credentials = value;
    } else {
      parameters[field] = value;
    }
  }
  return { name: name.trim(), templateId: template.id, parameters };
}

export function missingRequiredTemplateCredentials(template, values = {}, credentials = []) {
  const needs = template?.parameters?.find((parameter) => parameter.field === "credentials")?.needs || [];
  return needs.filter((need) => {
    if (!need.required) return false;
    const id = values.credentials?.[need.id];
    const credential = credentials.find((item) => item.id === id);
    if (!credential || credential.kind !== need.kind) return true;
    if (need.kind === "env") return !need.anyKeys?.some((key) => credential.envKeys?.includes(key));
    if (need.kind === "file") return credential.envVar !== need.envVar;
    return false;
  });
}

// Only opencode: Claude Code and Codex often use a direct API key or login,
// which a preselected gateway would send to the wrong place.
export function gatewayToPreselect(template, gateways, selected, alreadyPreselected) {
  const templateId = template?.id;
  if ((template?.instance?.agentType || "opencode") !== "opencode" || template?.instance?.llmBaseUrl) return "";
  if (!templateId || alreadyPreselected.has(templateId) || gateways.length !== 1) return "";
  alreadyPreselected.add(templateId);
  return selected || gateways[0].name;
}

export function buildSaveAsTemplateBody({ name, description = "", shared = false }) {
  return { name: name.trim(), description: description.trim(), shared: shared === true };
}
