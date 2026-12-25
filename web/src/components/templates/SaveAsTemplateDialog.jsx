import React, { useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "../ui/dialog";
import { Checkbox } from "../ui/checkbox";
import { buildSaveAsTemplateBody } from "./templateUse.js";

export function SaveAsTemplateDialog({ open, onOpenChange, instanceId, payload, user, onCreated, labelsEntered = false }) {
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [shared, setShared] = useState(false);
  const [openParameters, setOpenParameters] = useState(false);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  async function submit(event) {
    event.preventDefault(); setSaving(true); setError("");
    try {
      const body = buildSaveAsTemplateBody({ name, description, shared });
      const template = instanceId ? await api.saveInstanceAsTemplate(instanceId, body) : await api.createTemplate({ ...(typeof payload === "function" ? payload() : payload), ...body, shared });
      onOpenChange(false); onCreated?.(template, openParameters);
    } catch (err) { setError(err.message); }
    finally { setSaving(false); }
  }
  const isAdmin = user?.role === "admin";
  return <Dialog open={open} onOpenChange={onOpenChange}><DialogContent><DialogHeader title="Save as template"/><form onSubmit={submit}><DialogBody className="space-y-3">
    <p className="text-sm text-muted-foreground">Save this setup so you can create agents from it with just a name.</p>
    {labelsEntered && <p className="text-sm text-muted-foreground">Custom pod labels aren’t copied into templates. Add them after creating an agent from this template.</p>}
    <label className="grid gap-1 text-sm">Template name<input required value={name} onChange={(e) => setName(e.target.value)} className="h-9 rounded-md border border-border bg-background px-3"/></label>
    <label className="grid gap-1 text-sm">Description <span className="text-xs text-muted-foreground">Optional</span><textarea value={description} onChange={(e) => setDescription(e.target.value)} className="min-h-16 rounded-md border border-border bg-background p-3"/></label>
    <label className="flex items-center gap-2 text-sm"><Checkbox checked={shared} onCheckedChange={setShared} disabled={!isAdmin}/> Shared by admins { !isAdmin && <span className="text-xs text-muted-foreground">Admins only</span> }</label>
    <label className="flex items-start gap-2 text-sm"><Checkbox checked={openParameters} onCheckedChange={setOpenParameters}/><span>Open the Parameters step next</span></label>
    <p className="text-xs text-muted-foreground">The agent name, passwords, and hostnames aren't saved. A saved configuration isn't kept in a shared template.</p>
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
  </DialogBody><DialogFooter><Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>Cancel</Button><Button type="submit" disabled={saving}>{saving ? "Saving…" : "Save template"}</Button></DialogFooter></form></DialogContent></Dialog>;
}
