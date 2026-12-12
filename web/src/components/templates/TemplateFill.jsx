import React from "react";
import { Button } from "../ui/button";
import { TagsField } from "../instance-dialog/TagsField.jsx";

export function TemplateFill({ template, name, onNameChange, values, onValuesChange, onChangeTemplate, reason = "", nameError = "" }) {
  const definitions = template?.parameters || [];
  const parameter = (field) => definitions.find((item) => item.field === field);
  const set = (field, value) => onValuesChange((current) => ({ ...current, [field]: value }));
  const fixed = template?.instance || {};
  return <div className="space-y-4">
    <div className="flex items-start justify-between gap-3"><div><h3 className="font-semibold">{template.name}</h3><p className="text-xs text-muted-foreground">{template.description || `${fixed.agentType || "Agent"} · ${fixed.mode || "persistent"}`}</p></div><Button type="button" variant="link" onClick={onChangeTemplate}>Change template</Button></div>
    {reason && <div role="alert" className="rounded-md border border-amber-500/50 bg-amber-500/10 p-3 text-sm text-amber-300">{reason}</div>}
    <label className="grid gap-1 text-sm">Name<input required aria-invalid={!!nameError} value={name} onChange={(e) => onNameChange(e.target.value)} className={`h-9 rounded-md border bg-background px-3 ${nameError ? "border-destructive" : "border-border"}`}/>{nameError && <span className="text-xs text-destructive">{nameError}</span>}</label>
    {parameter("taskInstructions") && <label className="grid gap-1 text-sm">Task instructions{parameter("taskInstructions").required && <span className="text-xs text-primary">Required</span>}<textarea value={values.taskInstructions || ""} onChange={(e) => set("taskInstructions", e.target.value)} className="min-h-24 rounded-md border border-border bg-background p-3"/></label>}
    {parameter("repos") && <label className="grid gap-1 text-sm">Repository{parameter("repos").required && <span className="text-xs text-primary">Required</span>}{parameter("repos").allowed?.length ? <select value={values.repos?.url || ""} onChange={(e) => set("repos", e.target.value ? { url: e.target.value } : "")} className="h-9 rounded-md border border-border bg-background px-2"><option value="">Choose a repository</option>{parameter("repos").allowed.map((repo) => <option key={repo.url} value={repo.url}>{repo.url}{repo.branch ? ` · branch ${repo.branch}, fixed by the template` : ""}</option>)}</select> : <input placeholder="git@example.com:team/repository.git" value={values.repos?.url || ""} onChange={(e) => set("repos", { url: e.target.value, ...(values.repos?.ref ? { ref: values.repos.ref } : {}) })} className="h-9 rounded-md border border-border bg-background px-3"/>}{!parameter("repos").allowed?.length && <input aria-label="Repository branch" placeholder="Branch (optional)" value={values.repos?.ref || ""} onChange={(e) => set("repos", { url: values.repos?.url || "", ref: e.target.value })} className="h-9 rounded-md border border-border bg-background px-3"/>}</label>}
    {parameter("tags") && <TagsField value={Array.isArray(values.tags) ? values.tags : []} onChange={(tags) => set("tags", tags)}/> }
    <section className="rounded-lg border border-border p-3"><h4 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Fixed by the template</h4><dl className="grid grid-cols-[8rem_1fr] gap-y-1 text-xs"><dt>Agent</dt><dd>{fixed.agentType || "—"} · {fixed.mode || "persistent"}</dd><dt>Capabilities</dt><dd>{Object.keys(fixed.capabilities || {}).join(", ") || "None"}</dd><dt>Credentials and setup</dt><dd>Template settings are applied as saved. Credential values are never shown here.</dd><dt>Repositories</dt><dd>{(fixed.repos || []).map((r) => r.url).join(", ") || "None"}</dd></dl></section>
  </div>;
}
