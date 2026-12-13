import React, { useEffect, useRef } from "react";
import { Button } from "../ui/button";
import { TagsField } from "../instance-dialog/TagsField.jsx";
import { gatewayToPreselect } from "./templateUse.js";
import { withDefaultCapabilities } from "./templateForm.js";

function CredentialNeedPicker({ need, credentials, value, onChange, showError }) {
  const matches = credentials.filter((credential) => credential.kind === need.kind && (need.kind === "env" ? need.anyKeys?.some((key) => credential.envKeys?.includes(key)) : need.kind === "file" ? credential.envVar === need.envVar : true));
  return <label className="grid gap-1 text-sm">{need.label}{need.required && <span className="text-xs text-primary">Required</span>}
    <select aria-label={need.label} aria-invalid={showError && need.required && !value} value={value || ""} onChange={(event) => onChange(event.target.value)} className={`h-9 rounded-md border bg-background px-2 ${showError && need.required && !value ? "border-destructive" : "border-border"}`}>
      <option value="">Choose a credential</option>{matches.map((credential) => <option key={credential.id} value={credential.id}>{credential.name}{credential.description ? ` · ${credential.description}` : ""}</option>)}
    </select>
    <span className="text-xs text-muted-foreground">{need.kind === "env" ? need.anyKeys?.join(" or ") : need.kind === "file" ? `File using ${need.envVar}` : need.kind}{need.help ? ` · ${need.help}` : ""}</span>
    {showError && need.required && !value && <span role="alert" className="text-xs text-destructive">Choose a credential for {need.label}.</span>}
    {matches.length === 0 && <span className="text-xs text-muted-foreground">No matching credentials. <a className="text-accent hover:underline" href="/credentials" target="_blank" rel="noopener noreferrer">Create one on the Credentials page</a>.</span>}
  </label>;
}

function CredentialsFields({ parameter, credentials, values, set, showRequiredErrors }) {
  if (!parameter) return null;
  const setCredential = (need, id) => {
    const next = { ...(values.credentials || {}) };
    if (id) next[need.id] = id;
    else delete next[need.id];
    set("credentials", next);
  };
  return <section className="space-y-3 rounded-lg border border-border p-3"><h4 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">Credentials</h4>
    {(parameter.needs || []).map((need) => <CredentialNeedPicker key={need.id} need={need} credentials={credentials} value={values.credentials?.[need.id]} showError={showRequiredErrors} onChange={(id) => setCredential(need, id)}/>)}
  </section>;
}

function GatewayField({ gateways, value, onChange }) {
  return <label className="grid gap-1 text-sm">LLM gateway<select aria-label="LLM gateway" value={value || ""} onChange={(event) => onChange(event.target.value)} className="h-9 rounded-md border border-border bg-background px-2"><option value="">Use the template&apos;s setting</option>{gateways.map((gateway) => <option key={gateway.name} value={gateway.name}>{gateway.name}</option>)}</select>{gateways.length === 0 && <span className="text-xs text-muted-foreground">No saved endpoints are available. An admin can add one in Settings.</span>}</label>;
}

function FixedTemplateSummary({ fixed, hasOpenCredentials, reposOpen, tagsOpen }) {
  return <section className="rounded-lg border border-border p-3"><h4 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Fixed by the template</h4><dl className="grid grid-cols-[8rem_1fr] gap-y-1 text-xs"><dt>Agent</dt><dd>{fixed.agentType || "—"} · {fixed.mode || "persistent"}</dd><dt>Capabilities</dt><dd>{Object.keys(withDefaultCapabilities(fixed).capabilities).join(", ") || "None"}</dd><dt>Credentials and setup</dt><dd>{hasOpenCredentials ? "Open credentials can be selected above; remaining setup is applied as saved." : "Template settings are applied as saved."} Credential values are never shown here.</dd><dt>Repositories</dt><dd>{reposOpen ? "Chosen above" : (fixed.repos || []).map((repo) => repo.url).join(", ") || "None"}</dd>{!tagsOpen && <><dt>Tags</dt><dd>{(fixed.tags || []).join(", ") || "None"}</dd></>}</dl></section>;
}

export function TemplateFill({ template, name, onNameChange, values, onValuesChange, onChangeTemplate, reason = "", nameError = "", credentials = [], gateways = [], showRequiredErrors = false }) {
  const definitions = template?.parameters || [];
  const parameter = (field) => definitions.find((item) => item.field === field);
  const set = (field, value) => onValuesChange((current) => ({ ...current, [field]: value }));
  const fixed = template?.instance || {};
  const credentialParameter = parameter("credentials");
  const gatewayParameter = parameter("llmGateway");
  const preselectedTemplates = useRef(new Set());
  useEffect(() => {
    if (!gatewayParameter) return;
    const gateway = gatewayToPreselect(template, gateways, values.llmGateway, preselectedTemplates.current);
    if (gateway && gateway !== values.llmGateway) onValuesChange((current) => current.llmGateway ? current : { ...current, llmGateway: gateway });
  }, [template?.id, gatewayParameter, gateways, onValuesChange]);
  return <div className="space-y-4">
    <div className="flex items-start justify-between gap-3"><div><h3 className="font-semibold">{template.name}</h3><p className="text-xs text-muted-foreground">{template.description || `${fixed.agentType || "Agent"} · ${fixed.mode || "persistent"}`}</p></div><Button type="button" variant="link" onClick={onChangeTemplate}>Change template</Button></div>
    {reason && <div role="alert" className="rounded-md border border-amber-500/50 bg-amber-500/10 p-3 text-sm text-amber-300">{reason}</div>}
    <label className="grid gap-1 text-sm">Name<input required aria-invalid={!!nameError} value={name} onChange={(event) => onNameChange(event.target.value)} className={`h-9 rounded-md border bg-background px-3 ${nameError ? "border-destructive" : "border-border"}`}/>{nameError && <span className="text-xs text-destructive">{nameError}</span>}</label>
    {parameter("taskInstructions") && <label className="grid gap-1 text-sm">Task instructions{parameter("taskInstructions").required && <span className="text-xs text-primary">Required</span>}<textarea value={values.taskInstructions || ""} onChange={(event) => set("taskInstructions", event.target.value)} className="min-h-24 rounded-md border border-border bg-background p-3"/></label>}
    {parameter("repos") && <label className="grid gap-1 text-sm">Repository{parameter("repos").required && <span className="text-xs text-primary">Required</span>}{parameter("repos").allowed?.length ? <select value={values.repos?.url || ""} onChange={(event) => set("repos", event.target.value ? { url: event.target.value } : "")} className="h-9 rounded-md border border-border bg-background px-2"><option value="">Choose a repository</option>{parameter("repos").allowed.map((repo) => <option key={repo.url} value={repo.url}>{repo.url}{repo.branch ? ` · branch ${repo.branch}, fixed by the template` : ""}</option>)}</select> : <input placeholder="git@example.com:team/repository.git" value={values.repos?.url || ""} onChange={(event) => set("repos", { url: event.target.value, ...(values.repos?.ref ? { ref: values.repos.ref } : {}) })} className="h-9 rounded-md border border-border bg-background px-3"/>}{!parameter("repos").allowed?.length && <input aria-label="Repository branch" placeholder="Branch (optional)" value={values.repos?.ref || ""} onChange={(event) => set("repos", { url: values.repos?.url || "", ref: event.target.value })} className="h-9 rounded-md border border-border bg-background px-3"/>}</label>}
    {parameter("tags") && <TagsField value={Array.isArray(values.tags) ? values.tags : []} onChange={(tags) => set("tags", tags)}/>}
    <CredentialsFields parameter={credentialParameter} credentials={credentials} values={values} set={set} showRequiredErrors={showRequiredErrors}/>
    {gatewayParameter && <GatewayField gateways={gateways} value={values.llmGateway} onChange={(gateway) => set("llmGateway", gateway)}/>}
    <FixedTemplateSummary fixed={fixed} hasOpenCredentials={!!credentialParameter} reposOpen={!!parameter("repos")} tagsOpen={!!parameter("tags")}/>
  </div>;
}
