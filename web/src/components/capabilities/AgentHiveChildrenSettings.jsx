import React, { useEffect, useState } from "react";
import { Button } from "../ui/button";
import { childrenSettings, childrenSettingsPayload } from "./agentHiveChildrenSettings.js";
import { api } from "../../lib/api";

export function AgentHiveChildrenSettings({ values, onChange, disabled, owner }) {
  const [templates, setTemplates] = useState([]);
  const [selected, setSelected] = useState("");
  const settings = childrenSettings(values);

  useEffect(() => {
    let live = true;
    api.listTemplates(owner).then((data) => {
      if (live) setTemplates(Array.isArray(data) ? data : []);
    }).catch(() => { if (live) setTemplates([]); });
    return () => { live = false; };
  }, [owner]);

  const update = (next) => onChange("children", childrenSettingsPayload({ ...values, children: next }).children);
  const add = () => {
    if (!selected || settings.templates.includes(selected)) return;
    update({ source: "templates", templates: [...settings.templates, selected] });
    setSelected("");
  };
  const labelFor = (id) => templates.find((template) => template.id === id)?.name || id;

  return <div className="mt-3 rounded-md border border-border p-3">
    <p className="mb-2 text-sm font-medium">Children can be created</p>
    <div className="flex flex-wrap gap-2">
      <Button type="button" size="sm" variant={settings.source === "any" ? "default" : "secondary"} disabled={disabled} onClick={() => update({ source: "any", templates: [] })}>With any setup</Button>
      <Button type="button" size="sm" variant={settings.source === "templates" ? "default" : "secondary"} disabled={disabled} onClick={() => update({ source: "templates", templates: settings.templates })}>Only from these templates</Button>
    </div>
    {settings.source === "templates" && <div className="mt-3 space-y-2">
      {templates.length === 0 && <p className="text-xs text-muted-foreground">Pick at least one template.</p>}
      <div className="flex flex-wrap gap-2">{settings.templates.map((id) => <span key={id} className="rounded-full border border-border px-2 py-1 text-xs">{labelFor(id)} <button type="button" disabled={disabled} aria-label={`Remove ${labelFor(id)}`} onClick={() => update({ source: "templates", templates: settings.templates.filter((item) => item !== id) })}>×</button></span>)}</div>
      <div className="flex gap-2">
        <select aria-label="Add template" className="min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-sm" value={selected} disabled={disabled} onChange={(event) => setSelected(event.target.value)}>
          <option value="">Choose a template…</option>{templates.filter((template) => !settings.templates.includes(template.id)).map((template) => <option key={template.id} value={template.id}>{template.name}</option>)}
        </select>
        <Button type="button" variant="secondary" size="sm" disabled={disabled || !selected} onClick={add}>Add template</Button>
      </div>
    </div>}
  </div>;
}
