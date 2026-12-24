import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";

const emptyRule = () => ({ apiGroups: "", resources: "", verbs: "", resourceNames: "" });
const split = (s) => s.split(",").map((v) => v.trim()).filter(Boolean);
// The core API group is "" in RBAC; the form shows and accepts it as "core".
const splitGroups = (s) => split(s).map((g) => (g === "core" ? "" : g));
const joinGroups = (groups) => (groups || []).map((g) => (g === "" ? "core" : g)).join(", ");

export function SandboxPermissionsGroup({ isAdmin }) {
  const [sets, setSets] = useState([]); const [name, setName] = useState(""); const [description, setDescription] = useState(""); const [rules, setRules] = useState([emptyRule()]); const [editing, setEditing] = useState(false); const [error, setError] = useState(""); const [busy, setBusy] = useState(false);
  const load = async () => { try { setSets(await api.getSandboxPermissionSets()); } catch (e) { setError(e.message); } };
  useEffect(() => { load(); }, []);
  const reset = () => { setName(""); setDescription(""); setRules([emptyRule()]); setEditing(false); };
  const save = async (event) => {
    event.preventDefault(); setBusy(true); setError("");
    const body = { name, description, rules: rules.map((rule) => ({ apiGroups: splitGroups(rule.apiGroups), resources: split(rule.resources), verbs: split(rule.verbs), ...(rule.resourceNames ? { resourceNames: split(rule.resourceNames) } : {}) })) };
    try { const result = editing ? await api.updateSandboxPermissionSet(name, body) : await api.createSandboxPermissionSet(body); await load(); reset(); if (editing) window.alert(`Saved. Takes effect immediately for ${(result.affectedAgents || []).length} agents.`); }
    catch (e) { setError(e.message); } finally { setBusy(false); }
  };
  const edit = (set) => { setName(set.name); setDescription(set.description); setRules(set.rules.map((r) => ({ apiGroups: joinGroups(r.apiGroups), resources: (r.resources || []).join(", "), verbs: (r.verbs || []).join(", "), resourceNames: (r.resourceNames || []).join(", ") }))); setEditing(true); };
  const remove = async (set) => { setError(""); try { await api.deleteSandboxPermissionSet(set.name); await load(); } catch (e) { setError(e.message); } };
  return <div className="space-y-5">
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    <div className="space-y-3">{sets.map((set) => <article key={set.name} className="rounded-lg border border-border p-4"><h3 className="font-medium">{set.name}</h3><p className="text-sm text-muted-foreground">{set.description}</p><pre className="mt-2 whitespace-pre-wrap text-xs">{JSON.stringify(set.rules, null, 2)}</pre>{isAdmin && <div className="mt-3 flex gap-2"><button type="button" onClick={() => edit(set)} className="text-sm underline">Edit</button><button type="button" onClick={() => remove(set)} className="text-sm text-destructive underline">Delete</button></div>}</article>)}</div>
    {!isAdmin && <p className="text-sm text-muted-foreground">Only administrators can create, edit, or delete sandbox permission sets.</p>}
    {isAdmin && <>
    <form onSubmit={save} className="space-y-3 rounded-lg border border-border p-4"><h3 className="font-medium">{editing ? "Edit permission set" : "Create permission set"}</h3>
      <label className="block text-sm">Name<input required disabled={editing} value={name} onChange={(e) => setName(e.target.value)} className="mt-1 block w-full rounded border border-border bg-background px-2 py-1" /></label>
      <label className="block text-sm">Description<input required value={description} onChange={(e) => setDescription(e.target.value)} className="mt-1 block w-full rounded border border-border bg-background px-2 py-1" /></label>
      {rules.map((rule, index) => <fieldset key={index} className="space-y-2 rounded border border-border p-3"><legend className="px-1 text-xs font-semibold">Rule {index + 1}</legend>{[["apiGroups", "API groups"], ["resources", "Resources"], ["verbs", "Verbs"], ["resourceNames", "Resource names (optional)"]].map(([key, label]) => <label key={key} className="block text-sm">{label}<input required={key !== "resourceNames"} value={rule[key]} onChange={(e) => setRules((all) => all.map((r, i) => i === index ? { ...r, [key]: e.target.value } : r))} placeholder={key === "apiGroups" ? "comma-separated; core for the core group" : "comma-separated"} className="mt-1 block w-full rounded border border-border bg-background px-2 py-1" /></label>)}{rules.length > 1 && <button type="button" onClick={() => setRules((all) => all.filter((_, i) => i !== index))} className="text-xs text-destructive underline">Remove rule</button>}</fieldset>)}
      <button type="button" onClick={() => setRules((all) => [...all, emptyRule()])} className="text-sm underline">Add rule</button>
      <p className="text-xs text-muted-foreground">Changes take effect immediately for attached agents. Only namespaced Role permissions are granted.</p><button disabled={busy} className="rounded bg-primary px-3 py-1.5 text-sm text-primary-foreground">{busy ? "Saving…" : "Save"}</button>{editing && <button type="button" onClick={reset} className="ml-2 text-sm underline">Cancel</button>}
    </form></>}
  </div>;
}
