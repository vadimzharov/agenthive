import React from "react";

const modes = ["fixed", "optional", "required"];
const labels = { fixed: "Fixed", optional: "Open, optional", required: "Open, required" };
const controlClass = "h-9 rounded-md border border-border bg-background px-2 text-sm text-foreground";

function CredentialNeedEditor({ need, index, needs, onChange, onRemove }) {
  const update = (change) => onChange(needs.map((item, i) => i === index ? { ...item, ...change } : item));
  return <fieldset className="grid gap-2 rounded border border-border p-2 sm:grid-cols-2">
    <legend className="sr-only">Credential need {index + 1}</legend>
    <label className="grid gap-1 text-xs text-muted-foreground">Need ID<input className={controlClass} placeholder="model" value={need.id} onChange={(event) => update({ id: event.target.value })}/></label>
    <label className="grid gap-1 text-xs text-muted-foreground">Label<input className={controlClass} placeholder="Model API key" value={need.label} onChange={(event) => update({ label: event.target.value })}/></label>
    <label className="grid gap-1 text-xs text-muted-foreground">Credential type<select className={controlClass} value={need.kind} onChange={(event) => update({ kind: event.target.value })}><option value="env">Environment variables</option><option value="file">File</option><option value="ssh">SSH key</option><option value="registry">Registry</option></select></label>
    {need.kind === "env" && <label className="grid gap-1 text-xs text-muted-foreground">Key names<input className={controlClass} placeholder="KEY_A, KEY_B" value={need.anyKeys} onChange={(event) => update({ anyKeys: event.target.value })}/></label>}
    {need.kind === "file" && <label className="grid gap-1 text-xs text-muted-foreground">File environment variable<input className={controlClass} placeholder="KUBECONFIG" value={need.envVar} onChange={(event) => update({ envVar: event.target.value })}/></label>}
    <label className="grid gap-1 text-xs text-muted-foreground">Help text<input className={controlClass} placeholder="Optional guidance" value={need.help} onChange={(event) => update({ help: event.target.value })}/></label>
    <div className="flex items-center justify-between gap-3"><label className="flex items-center gap-2 text-sm text-foreground"><input type="checkbox" checked={need.required} onChange={(event) => update({ required: event.target.checked })}/>Required</label><button type="button" className="text-xs text-destructive" onClick={onRemove}>Remove need</button></div>
  </fieldset>;
}

function CredentialNeedsEditor({ needs, onChange }) {
  return <section className="space-y-3 rounded-md border border-border p-3"><div><h3 className="text-sm font-medium">Credentials</h3><p className="text-xs text-muted-foreground">Let the deployer choose credentials for this setup.</p></div>
    {needs.map((need, index) => <CredentialNeedEditor key={need.key || index} need={need} index={index} needs={needs} onChange={onChange} onRemove={() => onChange(needs.filter((_, i) => i !== index))}/>)}
    {needs.length < 10 && <button type="button" className="text-xs text-accent" onClick={() => onChange([...needs, { key: `need-${Date.now()}`, id: "", label: "", kind: "env", anyKeys: "", envVar: "", help: "", required: false }])}>+ Add credential need</button>}
  </section>;
}

function OpenFieldMode({ field, title, help, value, onChange, form, setForm, repoRows, setRepoRows }) {
  const current = value[field] || { mode: "fixed" };
  const update = (change) => onChange({ ...value, [field]: { ...current, ...change } });
  return <section className="space-y-3 rounded-md border border-border p-3">
    <div className="flex flex-wrap items-center justify-between gap-3"><div><h3 className="text-sm font-medium">{title}</h3><p className="text-xs text-muted-foreground">{help}</p></div><div className="flex rounded border border-border" role="group" aria-label={`${title} parameter mode`}>{modes.map((mode) => <button key={mode} type="button" aria-pressed={current.mode === mode} className={`px-2 py-1 text-xs ${current.mode === mode ? "bg-accent/15 text-accent" : "text-muted-foreground"}`} onClick={() => update({ mode })}>{labels[mode]}</button>)}</div></div>
    {field === "taskInstructions" && current.mode !== "fixed" && <label className="grid gap-1 text-xs text-muted-foreground">Default instructions (optional)<textarea className="min-h-20 w-full rounded border border-border bg-background p-2 text-sm text-foreground" value={form.taskInstructions} onChange={(event) => setForm((state) => ({ ...state, taskInstructions: event.target.value }))}/></label>}
    {field === "repos" && current.mode !== "fixed" && <div className="space-y-2"><label className="flex items-center gap-2 text-sm"><input type="radio" checked={current.allowedMode !== "any"} onChange={() => update({ allowedMode: "list" })}/>One of these repositories</label><label className="flex items-center gap-2 text-sm"><input type="radio" checked={current.allowedMode === "any"} onChange={() => update({ allowedMode: "any" })}/>Any SSH URL</label>{current.allowedMode !== "any" && <div className="space-y-2">{repoRows.map((repo, index) => <div key={repo.key || index} className="grid grid-cols-[1fr_1fr_auto] gap-2"><label className="sr-only" htmlFor={`template-repo-${index}`}>Allowed SSH URL</label><input id={`template-repo-${index}`} aria-label="Allowed SSH URL" className={controlClass} value={repo.url} onChange={(event) => setRepoRows(repoRows.map((item, i) => i === index ? { ...item, url: event.target.value } : item))}/><input aria-label="Fixed branch" placeholder="Branch (optional)" className={controlClass} value={repo.ref || ""} onChange={(event) => setRepoRows(repoRows.map((item, i) => i === index ? { ...item, ref: event.target.value } : item))}/><button type="button" className="text-xs text-destructive" onClick={() => setRepoRows(repoRows.filter((_, i) => i !== index))}>Remove</button></div>)}<button type="button" className="text-xs text-accent" onClick={() => setRepoRows([...repoRows, { key: `parameter-${Date.now()}`, url: "", ref: "" }])}>+ Add repository</button></div>}</div>}
  </section>;
}

export function ParametersStep({ value = {}, onChange, form, setForm, repoRows = form.repos, setRepoRows = (rows) => setForm((state) => ({ ...state, repos: rows })), credentialNeeds = [], onCredentialNeedsChange = () => {}, gatewayOpen = false, onGatewayOpenChange = () => {} }) {
  const fields = [["taskInstructions", "Task instructions", "What the task agent should do."], ["repos", "Repositories", "The SSH key comes from the Credentials step, unless you open it below."], ["tags", "Tags", "Added to the template's tags."]];
  return <div className="space-y-4">
    {fields.map(([field, title, help]) => <OpenFieldMode key={field} field={field} title={title} help={help} value={value} onChange={onChange} form={form} setForm={setForm} repoRows={repoRows} setRepoRows={setRepoRows}/>)}
    <CredentialNeedsEditor needs={credentialNeeds} onChange={onCredentialNeedsChange}/>
    <section className="rounded-md border border-border p-3"><label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={gatewayOpen} onChange={(event) => onGatewayOpenChange(event.target.checked)}/>Let deployers choose an LLM gateway</label><p className="mt-1 text-xs text-muted-foreground">The selected saved endpoint supplies its base URL and models.</p></section>
  </div>;
}
