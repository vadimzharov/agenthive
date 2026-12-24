import React, { useContext, useEffect, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { api } from "../../lib/api";
import { parsePermissionRule } from "../../lib/sandboxPermissionRules";
import { PermissionRulesTable } from "../PermissionRulesTable";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { ConfirmDialog } from "../ui/confirm-dialog";
import { SettingsGroupContext } from "./SettingCard";
import { sameSettingValue } from "./dirtyRegistry";
import { Input } from "../ui/input";

const emptyRule = () => ({ apiGroups: "", resources: "", verbs: "", resourceNames: "" });

export function SandboxPermissionsGroup({ isAdmin }) {
  const [sets, setSets] = useState([]);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [rules, setRules] = useState([emptyRule()]);
  const [editing, setEditing] = useState(false);
  const [formOpen, setFormOpen] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [deleting, setDeleting] = useState(null);
  const [savedMessage, setSavedMessage] = useState("");
  const [baseline, setBaseline] = useState(null);
  const { group, registry } = useContext(SettingsGroupContext);
  const currentValue = { name, description, rules };
  const dirty = formOpen && !sameSettingValue(currentValue, baseline);

  useEffect(() => {
    registry?.set("sandbox-permission-set-editor", group, dirty);
    return () => registry?.set("sandbox-permission-set-editor", group, false);
  }, [registry, group, dirty]);

  const load = async () => { try { setSets(await api.getSandboxPermissionSets()); } catch (e) { setError(e.message); } };
  useEffect(() => { load(); }, []);

  const reset = () => { setName(""); setDescription(""); setRules([emptyRule()]); setBaseline(null); setEditing(false); setFormOpen(false); setError(""); };
  const save = async (event) => {
    event.preventDefault(); setBusy(true); setError("");
    const body = { name, description, rules: rules.map(parsePermissionRule) };
    try {
      const result = editing ? await api.updateSandboxPermissionSet(name, body) : await api.createSandboxPermissionSet(body);
      await load(); reset();
      const affected = (result?.affectedAgents || []).length;
      setSavedMessage(editing ? `Saved. Takes effect immediately for ${affected} ${affected === 1 ? "agent" : "agents"}.` : "Permission set created.");
    } catch (e) { setError(e.message); } finally { setBusy(false); }
  };
  const edit = (set) => {
    setSavedMessage("");
    setName(set.name); setDescription(set.description);
    const nextRules = set.rules.map((rule) => ({ apiGroups: (rule.apiGroups || []).map((g) => g === "" ? "core" : g).join(", "), resources: (rule.resources || []).join(", "), verbs: (rule.verbs || []).join(", "), resourceNames: (rule.resourceNames || []).join(", ") }));
    setRules(nextRules); setBaseline({ name: set.name, description: set.description, rules: nextRules });
    setEditing(true); setFormOpen(true); setError("");
  };
  const deleteSet = async () => {
    await api.deleteSandboxPermissionSet(deleting.name);
    await load();
  };

  return <div className="space-y-4">
    {error && !formOpen && <p role="alert" className="text-sm text-destructive">{error}</p>}
    {savedMessage && <p role="status" className="text-sm text-emerald-400">{savedMessage}</p>}
    {isAdmin && !formOpen && <div><Button onClick={() => { const initial = { name: "", description: "", rules: [emptyRule()] }; setName(initial.name); setDescription(initial.description); setRules(initial.rules); setBaseline(initial); setFormOpen(true); setEditing(false); setSavedMessage(""); }}><Plus className="h-4 w-4" /> New permission set</Button></div>}
    {sets.map((set) => <Card key={set.name} className="p-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div><h3 className="font-semibold text-foreground">{set.name}</h3><p className="mt-1 text-sm text-muted-foreground">{set.description}</p></div>
        {isAdmin && <div className="flex gap-2"><Button variant="secondary" size="sm" onClick={() => edit(set)}>Edit</Button><Button variant="danger" size="sm" onClick={() => setDeleting(set)}>Delete</Button></div>}
      </div>
      <PermissionRulesTable rules={set.rules} />
    </Card>)}
    {!isAdmin && sets.length === 0 && <p className="text-sm text-muted-foreground">No sandbox permission sets are available.</p>}
    {!isAdmin && <p className="text-sm text-muted-foreground">Only administrators can create, edit, or delete sandbox permission sets.</p>}
    {isAdmin && formOpen && <Card className="p-4">
      <form onSubmit={save} className="space-y-4">
        <h3 className="font-semibold text-foreground">{editing ? "Edit permission set" : "New permission set"}</h3>
        <label className="block space-y-1 text-sm">Name<Input required disabled={editing} value={name} onChange={(e) => setName(e.target.value)} /></label>
        <label className="block space-y-1 text-sm">Description<Input required value={description} onChange={(e) => setDescription(e.target.value)} /></label>
        <div className="space-y-2">
          <div className="hidden grid-cols-[1fr_1fr_1fr_1fr_auto] gap-2 px-1 text-xs font-medium text-muted-foreground sm:grid"><span>API groups</span><span>Resources</span><span>Verbs</span><span>Resource names (optional)</span><span className="w-8" /></div>
          {rules.map((rule, index) => <div key={index} className="grid gap-2 sm:grid-cols-[1fr_1fr_1fr_1fr_auto]">
            {[["apiGroups", "API groups", "core, apps"], ["resources", "Resources", "pods, deployments"], ["verbs", "Verbs", "get, list, create"], ["resourceNames", "Resource names (optional)", "Any name"]].map(([key, label, placeholder]) => <Input key={key} aria-label={`Rule ${index + 1} ${label}`} required={key !== "resourceNames"} value={rule[key]} onChange={(e) => setRules((all) => all.map((current, i) => i === index ? { ...current, [key]: e.target.value } : current))} placeholder={placeholder} />)}
            <Button type="button" variant="ghost" size="icon" aria-label={`Remove rule ${index + 1}`} title={`Remove rule ${index + 1}`} disabled={rules.length === 1} onClick={() => setRules((all) => all.filter((_, i) => i !== index))}><Trash2 className="h-4 w-4" /></Button>
          </div>)}
        </div>
        <div className="flex flex-wrap gap-2"><Button type="button" variant="secondary" size="sm" onClick={() => setRules((all) => [...all, emptyRule()])}><Plus className="h-4 w-4" /> Add rule</Button></div>
        <p className="text-xs text-muted-foreground">Changes take effect immediately for attached agents. Only namespaced Role permissions are granted.</p>
        {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        <div className="flex justify-end gap-2"><Button type="button" variant="secondary" onClick={reset}>Cancel</Button><Button disabled={busy}>{busy ? "Saving…" : "Save"}</Button></div>
      </form>
    </Card>}
    <ConfirmDialog open={!!deleting} onOpenChange={(open) => !open && setDeleting(null)} title={`Delete permission set “${deleting?.name || ""}”?`} description="Agents using this set must have it detached before it can be deleted." confirmLabel="Delete permission set" onConfirm={deleteSet} />
  </div>;
}
