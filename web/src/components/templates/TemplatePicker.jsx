import React, { useMemo, useState } from "react";
import { Lock, Search } from "lucide-react";
import { groupAndSearchTemplates, templateUseReason } from "./templateUse.js";

export function TemplatePicker({ templates = [], user, gatingSettings, toolboxImages = [], selectedId, onSelect }) {
  const [search, setSearch] = useState("");
  const groups = useMemo(() => groupAndSearchTemplates(templates, search), [templates, search]);
  const renderGroup = (title, rows) => rows.length > 0 && <section className="space-y-2"><h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">{title}</h3>{rows.map((template) => {
    const reason = templateUseReason(template, { user, gatingSettings, toolboxImages });
    return <button type="button" key={template.id} onClick={() => onSelect(template)} className={`w-full rounded-lg border p-3 text-left ${selectedId === template.id ? "border-primary bg-primary/5" : "border-border hover:bg-muted/40"}`}>
      <span className="flex items-center justify-between gap-3"><strong>{template.name}</strong>{template.builtIn && <span className="ml-2 rounded bg-muted px-1.5 py-0.5 text-[10px]">Built-in</span>}{reason && <span className="text-xs text-amber-500"><Lock className="mr-1 inline h-3 w-3"/>Unavailable</span>}</span>
      <span className="mt-1 block text-xs text-muted-foreground">{template.description || `${template.instance?.agentType || "Agent"} · ${template.instance?.mode || "persistent"}`}</span>
      {reason && selectedId === template.id && <span className="mt-2 block text-xs text-amber-500">{reason}</span>}
    </button>;
  })}</section>;
  return <div className="space-y-5"><label className="relative block"><Search className="absolute left-3 top-2.5 h-4 w-4 text-muted-foreground"/><input aria-label="Search templates" placeholder="Search templates" value={search} onChange={(e) => setSearch(e.target.value)} className="h-9 w-full rounded-md border border-border bg-background pl-9 pr-3 text-sm"/></label>
    {renderGroup("Built-in", groups.builtIn)}{renderGroup("Mine", groups.mine)}{renderGroup("Shared by admins", groups.shared)}
    {!groups.builtIn.length && !groups.mine.length && !groups.shared.length && <p className="text-sm text-muted-foreground">No templates match your search.</p>}
  </div>;
}
