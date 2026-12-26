import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { presetCondition, presetIsInvalid, presetRuleSummaries } from "../network/egressPresetHelpers.js";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";

const nameOf = (preset) => preset.metadata?.name || preset.name;

// Edits the agent's own egress presets. onPreview gets the diagrams for the
// selection, or an error text; nothing is saved until Save.
export function AgentPresetEditor({ instance, presets, onPreview, onCancel, onSaved }) {
  const saved = instance.spec.egressPresets || [];
  const [selected, setSelected] = useState(saved);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const id = instance.spec.id;
  const changed = selected.length !== saved.length || selected.some((name) => !saved.includes(name));

  useEffect(() => {
    let active = true;
    onPreview({ loading: true });
    const timer = setTimeout(() => {
      api.previewInstanceNetwork(id, selected)
        .then((result) => { if (active) onPreview({ diagrams: result.diagrams, error: "", loading: false }); })
        .catch((e) => { if (active) onPreview({ error: `The preview failed. ${e.message}`, loading: false }); });
    }, 300);
    return () => { active = false; clearTimeout(timer); };
  }, [id, selected, onPreview]);

  async function save() {
    setSaving(true);
    setError("");
    try { await api.updateInstance(id, { egressPresets: selected }); onSaved(selected); }
    catch (e) { setError(e.message); setSaving(false); }
  }

  const known = presets.map(nameOf);
  const title = (preset) => preset.spec?.displayName || nameOf(preset);
  const sorted = [...presets].sort((a, b) => title(a).localeCompare(title(b)));
  return (
    <section className="rounded-lg border border-border bg-card p-4 sm:p-5" aria-label="Edit egress presets">
      <h3 className="text-sm font-semibold">Egress presets</h3>
      <p className="mt-1 text-xs text-muted-foreground">Tick a preset to see what it opens. Applies to the agent and its sandbox, with no restart.</p>
      <div className="mt-4 grid gap-x-6 gap-y-3 md:grid-cols-2">
        {sorted.map((preset) => {
          const name = nameOf(preset);
          const required = preset.spec?.attach === "required";
          const invalid = presetIsInvalid(preset);
          const checked = required || selected.includes(name);
          const note = required ? "Required by your admin" : invalid ? presetCondition(preset)?.message || "Invalid" : presetRuleSummaries(preset).map((line) => line.replace(/^→\s*/, "")).join("; ");
          return (
            <label key={name} className="flex items-start gap-3 text-sm">
              <Checkbox className="mt-0.5 border-muted-foreground/60" checked={checked} disabled={saving || required || (invalid && !checked)} onCheckedChange={(on) => setSelected((current) => on ? [...current, name] : current.filter((item) => item !== name))} />
              <span className="min-w-0"><span className="block">{preset.spec?.displayName || name}</span><span className={`block break-words text-xs ${invalid ? "text-orange-400" : "text-muted-foreground"}`}>{note}</span></span>
            </label>
          );
        })}
        {selected.filter((name) => !known.includes(name)).map((name) => (
          <label key={name} className="flex items-start gap-3 text-sm">
            <Checkbox className="mt-0.5 border-muted-foreground/60" checked disabled={saving} onCheckedChange={() => setSelected((current) => current.filter((item) => item !== name))} />
            <span><span className="block">{name}</span><span className="block text-xs text-orange-400">This preset no longer exists.</span></span>
          </label>
        ))}
      </div>
      {presets.length === 0 && <p className="mt-3 text-sm text-muted-foreground">There are no egress presets. An admin creates them on the Network page.</p>}
      <div className="mt-4 flex flex-wrap items-center justify-end gap-2">
        {error && <p role="alert" className="mr-auto text-sm text-destructive">{error}</p>}
        <Button type="button" variant="secondary" disabled={saving} onClick={onCancel}>Cancel</Button>
        <Button type="button" disabled={saving || !changed} onClick={save}>{saving ? "Saving…" : "Save"}</Button>
      </div>
    </section>
  );
}
