import { specToForm } from "../instance-dialog/specToForm.js";

// Template instances use the same form model as the instance editor. Only
// template name and per-instance host fields are intentionally reset.
export function templateInstanceToForm(instance = {}, emptyForm = {}) {
  const spec = instance.spec || instance;
  const form = specToForm(spec, emptyForm);
  return {
    ...form,
    name: "",
    ingressHost: "",
    repos: (spec.repos || []).map((repo, index) => ({ key: `template-${index}`, url: repo.url || "", ref: repo.ref || repo.branch || "" })),
  };
}

// What an agent gets when its template saves no capabilities, as in the API.
export const DEFAULT_TEMPLATE_CAPABILITIES = { toolbox: {}, terminal: {} };

// withDefaultCapabilities keeps "none saved" (the default set) apart from an
// empty object (no capabilities).
export function withDefaultCapabilities(instance = {}) {
  return instance.capabilities == null ? { ...instance, capabilities: structuredClone(DEFAULT_TEMPLATE_CAPABILITIES) } : instance;
}

// toolboxForTemplate returns the catalog entry a template uses, or undefined
// when it has its own repository and tag, or no entry matches.
export function toolboxForTemplate(instance = {}, images = []) {
  const name = instance.capabilities?.toolbox?.image;
  if (name) return images.find((image) => image.name === name);
  if (instance.toolsImageRepository || instance.toolsImageTag) return images.find((image) => image.repository === instance.toolsImageRepository && image.tag === instance.toolsImageTag);
  return images.find((image) => image.isDefault);
}
