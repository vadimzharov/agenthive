import { specToForm } from "../instance-dialog/specToForm.js";

// Template instances use the same form model as the instance editor. Only
// template name and per-instance host fields are intentionally reset.
export function templateInstanceToForm(instance = {}, emptyForm = {}) {
  const spec = instance.spec || instance;
  const form = specToForm(spec, emptyForm, "NONE");
  return {
    ...form,
    name: "",
    ingressHost: "",
    repos: (spec.repos || []).map((repo, index) => ({ key: `template-${index}`, url: repo.url || "", ref: repo.ref || repo.branch || "" })),
  };
}
