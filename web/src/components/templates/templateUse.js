export function templateUseReason(template, { user, gatingSettings } = {}) {
  if (!template) return "Pick a template first.";
  if (user?.role === "admin") return "";
  const spec = template.instance || {};
  const fields = [];
  const caps = spec.capabilities || {};
  if (caps.buildkit && gatingSettings?.allowBuildkit !== true) fields.push("BuildKit");
  if (caps["k8s-sandbox"] && gatingSettings?.allowK8sSandbox !== true) fields.push("Kubernetes sandbox");
  const runtimeClass = spec.runtimeClassName || spec.runtimeClass;
  if (runtimeClass && gatingSettings?.allowedRuntimeClasses &&
      !gatingSettings.allowedRuntimeClasses.includes(runtimeClass) &&
      runtimeClass !== gatingSettings.defaultRuntimeClass) fields.push("runtime class");
  return fields.length ? `This template uses ${fields.join(" and ")}, which your settings don't allow.` : "";
}

export function groupAndSearchTemplates(templates = [], search = "") {
  const q = search.trim().toLocaleLowerCase();
  const matches = templates.filter((t) => !q || `${t.name || ""} ${t.description || ""} ${t.instance?.agentType || ""} ${t.instance?.mode || ""}`.toLocaleLowerCase().includes(q));
  return {
    mine: matches.filter((t) => !t.shared),
    shared: matches.filter((t) => t.shared),
  };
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
      if (allowed.length) {
        const match = allowed.find((item) => item.url === repo.url);
        if (match?.branch) repo.ref = match.branch;
      }
      if (allowed.length && repo.url) {
          const match = allowed.find((item) => item.url === repo.url);
          parameters.repos = [{ url: repo.url, ...(match?.branch ? { ref: match.branch } : {}) }];
        } else if (repo.url) {
          parameters.repos = [{ url: repo.url, ...(repo.ref ? { ref: repo.ref } : {}) }];
        }
    } else if (field === "tags") {
      parameters.tags = Array.isArray(value) ? value : value.split(",").map((tag) => tag.trim()).filter(Boolean);
    } else {
      parameters[field] = value;
    }
  }
  return { name: name.trim(), templateId: template.id, parameters };
}

export function buildSaveAsTemplateBody({ name, description = "", shared = false }) {
  return { name: name.trim(), description: description.trim(), shared: shared === true };
}
