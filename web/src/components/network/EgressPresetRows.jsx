import React from "react";
import { cn } from "../../lib/utils";
import { Checkbox } from "../ui/checkbox";
import { missingPresets, presetName, presetRow } from "./egressProxyFields.js";

const PILL = "rounded border border-orange-500/40 px-1.5 py-px text-[10px] font-semibold uppercase tracking-[0.05em] text-orange-400";

// One row per egress preset, with what it means for an agent on the proxy.
// `selected` is the agent's own selection. Presets that the admin requires are
// shown as checked, but never become part of it.
export function EgressPresetRows({ presets = [], selected = [], mode = "off", proxyOn = false, disabled = false, onChange }) {
  const toggle = (name, on) => onChange?.(on ? [...selected, name] : selected.filter((item) => item !== name));
  const gone = missingPresets(selected, presets);
  if (!presets.length && !gone.length) return <p className="text-xs text-muted-foreground">There are no egress presets. An admin creates them on the Network page.</p>;
  return (
    <div className="space-y-2">
      {presets.map((preset) => {
        const row = presetRow({ preset, mode, proxyOn, selected });
        return (
          <label key={presetName(preset)} className={cn("flex items-start gap-3 rounded-[10px] border border-border px-3 py-2.5", row.disabled && "opacity-70")}>
            <Checkbox className="mt-0.5 border-muted-foreground/60" checked={row.checked} disabled={disabled || row.disabled} onCheckedChange={(on) => toggle(row.name, on === true)} />
            <span className="min-w-0 flex-1 text-xs text-muted-foreground">
              <span className="flex flex-wrap items-center gap-1.5">
                <span className="text-[13px] font-semibold text-foreground">{row.title}</span>
                {row.pill && <span className={PILL}>{row.pill}</span>}
              </span>
              {row.notes.map((note) => <span key={note} className="block break-words">{note}</span>)}
              {row.problem && <span className="block break-words text-orange-400">{row.problem}</span>}
              {row.rules.map((rule, index) => <span key={index} className="block break-words">{rule}</span>)}
              {row.warning && <span className="mt-1 block text-orange-400">{row.warning}</span>}
            </span>
          </label>
        );
      })}
      {gone.map((name) => (
        <label key={name} className="flex items-start gap-3 rounded-[10px] border border-border px-3 py-2.5">
          <Checkbox className="mt-0.5 border-muted-foreground/60" checked disabled={disabled} onCheckedChange={() => toggle(name, false)} />
          <span className="text-xs"><span className="block text-[13px] font-semibold">{name}</span><span className="block text-orange-400">This preset no longer exists.</span></span>
        </label>
      ))}
    </div>
  );
}
