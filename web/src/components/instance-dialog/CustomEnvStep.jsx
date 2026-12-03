import React from "react";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { validateCustomEnvRows } from "./customEnv.js";

export function CustomEnvStep({ rows = [], onChange }) {
  const validation = validateCustomEnvRows(rows);
  const update = (index, field, value) => onChange(rows.map((row, i) => i === index ? { ...row, [field]: value } : row));
  const move = (index, offset) => {
    const target = index + offset;
    if (target < 0 || target >= rows.length) return;
    const next = [...rows];
    [next[index], next[target]] = [next[target], next[index]];
    onChange(next);
  };

  return (
    <section className="mt-6 border-t border-border pt-5" aria-label="Environment variables">
      <div className="mb-2 flex items-center justify-between gap-3">
        <b className="text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground">Environment variables · {rows.length}</b>
        <Button type="button" variant="secondary" size="sm" onClick={() => onChange([...rows, { name: "", value: "" }])}>
          <Plus className="mr-1 h-3.5 w-3.5" /> Add variable
        </Button>
      </div>
      <p className="mb-3 text-xs text-muted-foreground">Set plain environment variables on the agent. Don't put secrets here, use an env credential.</p>
      {rows.length === 0 ? (
        <p className="rounded-[10px] border border-dashed border-border px-4 py-4 text-center text-[13px] text-muted-foreground">No custom environment variables.</p>
      ) : (
        <div className="space-y-2">
          {rows.map((row, index) => (
            <div className="flex flex-wrap items-center gap-2" key={`env-${index}`}>
              <Input aria-label={`Variable ${index + 1} name`} placeholder="NAME" value={row.name} onChange={(event) => update(index, "name", event.target.value)} className="min-w-[120px] flex-1 font-mono" />
              <Input aria-label={`Variable ${index + 1} value`} placeholder="Value" value={row.value} onChange={(event) => update(index, "value", event.target.value)} className="min-w-[160px] flex-[2] font-mono" />
              <div className="flex gap-1">
                <Button type="button" variant="secondary" size="sm" aria-label={`Move ${row.name || `variable ${index + 1}`} up`} disabled={index === 0} onClick={() => move(index, -1)}><ArrowUp className="h-3.5 w-3.5" /></Button>
                <Button type="button" variant="secondary" size="sm" aria-label={`Move ${row.name || `variable ${index + 1}`} down`} disabled={index === rows.length - 1} onClick={() => move(index, 1)}><ArrowDown className="h-3.5 w-3.5" /></Button>
                <Button type="button" variant="secondary" size="sm" aria-label={`Remove ${row.name || `variable ${index + 1}`}`} onClick={() => onChange(rows.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
              </div>
            </div>
          ))}
        </div>
      )}
      {validation && <p role="alert" className="mt-2 text-xs text-destructive">{validation}</p>}
      <p className="mt-2 text-[11px] text-muted-foreground">Up to 10 variables; names use letters, digits, and underscores, and each value is limited to 4 KiB.</p>
    </section>
  );
}
