import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Copy, MoreHorizontal, Pencil, Plus, Trash2, Users, RotateCcw, Eye, EyeOff } from "lucide-react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { PageHeader } from "../ui/PageHeader";
import { Card } from "../ui/card";
import { Table, Thead, Tbody, Tr, Th, Td } from "../ui/table";
import { InstanceDialog } from "../InstanceDialog";
import { ConfirmDialog } from "../ui/confirm-dialog";
import { templateActions } from "./templateActions";
import { templateAccessLabel, templateOwnerLabel, templateParametersLabel } from "./templateLabels.js";
import { AskHelperControl } from "../helper/AskHelperControl.jsx";


export function TemplatesPage({ user, authMode, onCreate, onCreateHelper }) {
  const isAdmin = authMode === "none" || user?.role === "admin";
  const [templates, setTemplates] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [search, setSearch] = useState("");
  const [show, setShow] = useState("all");
  const [owner, setOwner] = useState("all");
  const [agentType, setAgentType] = useState("all");
  const [editing, setEditing] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const [resetting, setResetting] = useState(null);
  const [hiding, setHiding] = useState(null);
  const [saving, setSaving] = useState(false);
  const [using, setUsing] = useState(null);

  const refresh = useCallback(async () => {
    setLoading(true); setError("");
    try { setTemplates(await api.listTemplates()); }
    catch (err) { setError(err.message); }
    finally { setLoading(false); }
  }, []);
  useEffect(() => { refresh(); }, [refresh]);
  const owners = useMemo(() => [...new Set(templates.map((t) => t.owner))].sort(), [templates]);
  const visible = templates.filter((t) => {
    if (show === "mine" && t.owner !== user?.subject) return false;
    if (show === "shared" && !t.shared) return false;
    if (owner !== "all" && t.owner !== owner) return false;
    if (agentType !== "all" && t.instance?.agentType !== agentType) return false;
    return !search || `${t.name} ${t.description}`.toLowerCase().includes(search.toLowerCase());
  });
  async function saveTemplate(template) {
    setSaving(true); setError("");
    try {
      const result = editing?.id ? await api.updateTemplate(editing.id, template) : await api.createTemplate(template);
      setTemplates((rows) => editing?.id ? rows.map((t) => t.id === result.id ? result : t) : [result, ...rows]);
      setEditing(null);
    } catch (err) { setError(err.message); throw err; }
    finally { setSaving(false); }
  }
  async function duplicate(t) {
    setError("");
    try {
      const copy = await api.createTemplate({ name: `${t.name} (copy)`, description: t.description, shared: false, instance: t.instance, parameters: t.parameters });
      setTemplates((rows) => [copy, ...rows]);
    } catch (err) { setError(err.message); }
  }
  async function toggleSharing(t) {
    try {
      const updated = await api.updateTemplate(t.id, { name: t.name, description: t.description, shared: !t.shared, instance: t.instance, parameters: t.parameters });
      setTemplates((rows) => rows.map((row) => row.id === t.id ? updated : row));
    } catch (err) { setError(err.message); }
  }
  async function setHidden(template, hidden) {
    const result = await api.setTemplateHidden(template.id, hidden);
    setTemplates((rows) => rows.map((t) => t.id === result.id ? result : t));
  }
  async function resetTemplate() {
    if (!resetting) return;
    const result = await api.resetTemplate(resetting.id);
    setTemplates((rows) => rows.map((t) => t.id === result.id ? result : t));
    setResetting(null);
  }
  async function hideTemplate() {
    if (!hiding) return;
    await setHidden(hiding, true);
    setHiding(null);
  }
  async function deleteTemplate() {
    if (!deleting) return;
    try { await api.deleteTemplate(deleting.id); setTemplates((rows) => rows.filter((t) => t.id !== deleting.id)); setDeleting(null); }
    catch (err) { throw err; }
  }
  return <div className="space-y-5">
    <PageHeader title="Templates" subtitle="Saved agent setups. Agents created from a template don't change when the template does." actions={<><Button onClick={() => setEditing({})}><Plus className="h-4 w-4"/> New template</Button><AskHelperControl isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="templates/list" conversationKey="templates-list" values={{ templateCount: templates.length, message: error }} /></>} />
    {error && <p role="alert" className="rounded-md border border-destructive/50 bg-destructive/10 p-3 text-sm text-destructive">{error}</p>}
    <Card className="overflow-hidden">
      <div className="flex flex-wrap items-end gap-3 border-b border-border p-3">
        <label className="grid gap-1 text-xs text-muted-foreground">Search<InputLike value={search} onChange={setSearch} placeholder="Template name…"/></label>
        <label className="grid gap-1 text-xs text-muted-foreground">Show<select className="h-9 rounded-md border border-border bg-background px-2 text-sm text-foreground" value={show} onChange={(e) => setShow(e.target.value)}><option value="all">All</option><option value="mine">Mine</option><option value="shared">Shared</option></select></label>
        {isAdmin && <label className="grid gap-1 text-xs text-muted-foreground">Owner<select className="h-9 rounded-md border border-border bg-background px-2 text-sm text-foreground" value={owner} onChange={(e) => setOwner(e.target.value)}><option value="all">All owners</option>{owners.map((o) => <option key={o} value={o}>{templateOwnerLabel({ owner: o, builtIn: o === "agenthive:builtin" })}</option>)}</select></label>}
        <label className="grid gap-1 text-xs text-muted-foreground">Agent type<select className="h-9 rounded-md border border-border bg-background px-2 text-sm text-foreground" value={agentType} onChange={(e) => setAgentType(e.target.value)}><option value="all">All agent types</option>{[...new Set(templates.map((t) => t.instance?.agentType).filter(Boolean))].map((type) => <option key={type}>{type}</option>)}</select></label>
      </div>
      <Table><Thead><Tr><Th>Name</Th><Th>Agent</Th><Th>Open fields</Th><Th>Access</Th>{isAdmin && <Th>Owner</Th>}<Th>Used by</Th><Th/></Tr></Thead><Tbody>
        {loading ? <Tr><Td colSpan={isAdmin ? 7 : 6} className="text-muted-foreground">Loading…</Td></Tr> : visible.length === 0 ? <Tr><Td colSpan={isAdmin ? 7 : 6} className="text-muted-foreground">{templates.length ? "No templates match these filters." : "No templates yet. Create a template to save an agent setup for reuse."}</Td></Tr> : visible.map((t) => {
          const actions = templateActions(t, user); const mode = t.instance?.mode || "persistent";
          return <Tr key={t.id}><Td><strong>{t.name}</strong>{t.builtIn && <span className="ml-2 rounded bg-muted px-1.5 py-0.5 text-[10px]">Built-in</span>}{t.edited && <span title="Edited from the built-in default" className="ml-1 rounded bg-muted px-1.5 py-0.5 text-[10px]">Edited</span>}{t.newerBuiltInAvailable && <span className="ml-1 rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px]">New default</span>}{t.hidden && <span className="ml-1 rounded bg-muted px-1.5 py-0.5 text-[10px]">Hidden</span>}{t.description && <p className="mt-1 text-xs text-muted-foreground">{t.description}</p>}</Td><Td>{t.instance?.agentType || "—"}<span className="ml-2 rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase">{mode}</span></Td><Td className="text-xs text-muted-foreground">{templateParametersLabel(t.parameters)}</Td><Td>{t.shared && !t.builtIn ? <span className="inline-flex items-center gap-1"><Users className="h-3 w-3"/>Shared</span> : templateAccessLabel(t)}</Td>{isAdmin && <Td className="text-muted-foreground">{templateOwnerLabel(t)}</Td>}<Td className="text-xs text-muted-foreground">{t.usedBy?.length ? t.usedBy.join(", ") : "—"}</Td><Td className="text-right whitespace-nowrap">
            <Button size="sm" variant="secondary" disabled={!actions.use} title={!actions.use ? "This built-in template is hidden by an admin." : undefined} onClick={() => setUsing(t)}>Use</Button>
            {actions.edit && <Button size="sm" variant="secondary" onClick={() => setEditing(t)}><Pencil className="h-3 w-3"/> Edit</Button>}
            <details className="relative inline-block ml-1"><summary aria-label={`Actions for ${t.name}`} className="inline-flex h-7 w-8 cursor-pointer list-none items-center justify-center rounded border border-border"><MoreHorizontal className="h-4 w-4"/></summary><div className="absolute right-0 z-20 mt-1 grid min-w-40 gap-1 rounded-md border border-border bg-card p-1 shadow-lg">
              <button className="rounded px-2 py-1.5 text-left text-sm hover:bg-muted" onClick={() => duplicate(t)}><Copy className="mr-1 inline h-3 w-3"/>Duplicate</button>
              {actions.share && <button className="rounded px-2 py-1.5 text-left text-sm hover:bg-muted" onClick={() => toggleSharing(t)}>{t.shared ? "Stop sharing" : "Share"}</button>}
              {actions.reset && <button className="rounded px-2 py-1.5 text-left text-sm hover:bg-muted" onClick={() => setResetting(t)}><RotateCcw className="mr-1 inline h-3 w-3"/>Reset to default</button>}
              {actions.hide && <button className="rounded px-2 py-1.5 text-left text-sm hover:bg-muted" onClick={() => setHiding(t)}><EyeOff className="mr-1 inline h-3 w-3"/>Hide</button>}
              {actions.show && <button className="rounded px-2 py-1.5 text-left text-sm hover:bg-muted" onClick={() => setHidden(t, false).catch((err) => setError(err.message))}><Eye className="mr-1 inline h-3 w-3"/>Show</button>}
              {actions.delete && <button className="rounded px-2 py-1.5 text-left text-sm text-destructive hover:bg-muted" onClick={() => setDeleting(t)}><Trash2 className="mr-1 inline h-3 w-3"/>Delete</button>}
            </div></details>
          </Td></Tr>;
        })}
      </Tbody></Table>
    </Card>
    <p className="text-xs text-muted-foreground"><b>Open fields</b> are supplied when a template is used; * marks required fields. <b>Used by</b> lists the orchestrators that may create agents from a template.</p>
    <InstanceDialog open={!!editing} onOpenChange={(open) => !open && setEditing(null)} user={user} authMode={authMode} instance={editing?.instance ? { spec: editing.instance } : null} templateMode={{ template: editing?.id ? editing : undefined, saving, onSaved: saveTemplate }}/>
    <InstanceDialog open={!!using} onOpenChange={(open) => !open && setUsing(null)} user={user} authMode={authMode} onCreate={onCreate} initialTemplate={using}/>
    <ConfirmDialog open={!!deleting} onOpenChange={(open) => !open && setDeleting(null)} title={`Delete template “${deleting?.name || ""}”?`} description={deleting?.usedBy?.length ? `Used by ${deleting.usedBy.join(", ")}.` : "Agents already created from it are not affected."} onConfirm={deleteTemplate}/>
    <ConfirmDialog open={!!resetting} onOpenChange={(open) => !open && setResetting(null)} title={`Reset “${resetting?.name || ""}” to its default?`} description="This replaces the built-in template's description, setup, and open fields. Hidden status is preserved." confirmLabel="Reset to default" destructive={false} onConfirm={resetTemplate}/>
    <ConfirmDialog open={!!hiding} onOpenChange={(open) => !open && setHiding(null)} title={`Hide “${hiding?.name || ""}”?`} description="The template will disappear from users' lists and cannot be deployed while hidden. You can show it again later." confirmLabel="Hide template" onConfirm={hideTemplate}/>
  </div>;
}

function InputLike({ value, onChange, ...props }) { return <input className="h-9 w-52 rounded-md border border-border bg-background px-2 text-sm text-foreground" value={value} onChange={(e) => onChange(e.target.value)} {...props}/>; }
