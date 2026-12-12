import React from "react";

const modes = ["fixed", "optional", "required"];
const labels = { fixed: "Fixed", optional: "Open, optional", required: "Open, required" };

export function ParametersStep({ value = {}, onChange, form, setForm, repoRows = form.repos, setRepoRows = (rows) => setForm((f) => ({ ...f, repos: rows })) }) {
  const update = (field, change) => onChange({ ...value, [field]: { ...(value[field] || {}), ...change } });
  return <div className="space-y-4">
    <p className="text-sm text-muted-foreground">Choose which fields people supply when they use this template. Everything else stays fixed.</p>
    {[
      ["taskInstructions", "Task instructions", "What the task agent should do."],
      ["repos", "Repositories", "The SSH key stays fixed from the Credentials step."],
      ["tags", "Tags", "Added to the template's tags."],
    ].map(([field, title, help]) => {
      const current = value[field] || { mode: "fixed" };
      return <section key={field} className="rounded-md border border-border p-3 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3"><div><h3 className="text-sm font-medium">{title}</h3><p className="text-xs text-muted-foreground">{help}</p></div><div className="flex rounded border border-border" role="group" aria-label={`${title} parameter mode`}>{modes.map((mode) => <button key={mode} type="button" aria-pressed={current.mode === mode} className={`px-2 py-1 text-xs ${current.mode === mode ? "bg-accent/15 text-accent" : "text-muted-foreground"}`} onClick={() => update(field, { mode })}>{labels[mode]}</button>)}</div></div>
        {field === "taskInstructions" && current.mode !== "fixed" && <textarea className="min-h-20 w-full rounded border border-border bg-background p-2 text-sm" placeholder="Default instructions (optional)" value={form.taskInstructions} onChange={(e) => setForm((f) => ({ ...f, taskInstructions: e.target.value }))} />}
        {field === "repos" && current.mode !== "fixed" && <div className="space-y-2"><label className="flex items-center gap-2 text-sm"><input type="radio" checked={current.allowedMode !== "any"} onChange={() => update(field, { allowedMode: "list" })}/> One of these repositories</label><label className="flex items-center gap-2 text-sm"><input type="radio" checked={current.allowedMode === "any"} onChange={() => update(field, { allowedMode: "any" })}/> Any SSH URL</label>{current.allowedMode !== "any" && <div className="space-y-2">{repoRows.map((repo, index) => <div key={repo.key || index} className="grid grid-cols-[1fr_1fr_auto] gap-2"><input aria-label="Allowed SSH URL" className="rounded border border-border bg-background px-2 py-1 text-sm" value={repo.url} onChange={(e) => setRepoRows(repoRows.map((r, i) => i === index ? { ...r, url: e.target.value } : r))}/><input aria-label="Fixed branch" placeholder="branch (optional)" className="rounded border border-border bg-background px-2 py-1 text-sm" value={repo.ref || ""} onChange={(e) => setRepoRows(repoRows.map((r, i) => i === index ? { ...r, ref: e.target.value } : r))}/><button type="button" className="text-xs text-destructive" onClick={() => setRepoRows(repoRows.filter((_, i) => i !== index))}>Remove</button></div>)}<button type="button" className="text-xs text-accent" onClick={() => setRepoRows([...repoRows, { key: `parameter-${Date.now()}`, url: "", ref: "" }])}>+ Add repository</button></div>}</div>}
      </section>;
    })}
  </div>;
}
