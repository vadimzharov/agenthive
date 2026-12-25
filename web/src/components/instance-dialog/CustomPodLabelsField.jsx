import React from "react";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { Field } from "../ui/label";
import { customPodLabelErrors, MAX_CUSTOM_POD_LABELS } from "./customPodLabels.js";

export function CustomPodLabelsField({ rows = [], onChange }) {
  const errors = customPodLabelErrors(rows);
  return <Field label="Labels" hint="Labels reach a running agent pod at its next restart, and a task agent on its next run. Kubernetes labels are separate from Tags, which only filter agents in AgentHive.">
    <div className="space-y-2">
      {rows.map((row, index) => <div key={`label-${index}`} className="grid gap-1 sm:grid-cols-[1fr_1fr_auto]">
        <Input aria-label={`Label ${index + 1} key`} placeholder="key" value={row.key} aria-invalid={!!errors[index]} onChange={(event) => onChange(rows.map((current, i) => i === index ? { ...current, key: event.target.value } : current))} />
        <Input aria-label={`Label ${index + 1} value`} placeholder="value" value={row.value} aria-invalid={!!errors[index]} onChange={(event) => onChange(rows.map((current, i) => i === index ? { ...current, value: event.target.value } : current))} />
        <Button type="button" variant="ghost" size="sm" aria-label={`Remove label ${index + 1}`} onClick={() => onChange(rows.filter((_, i) => i !== index))}><Trash2 className="h-3.5 w-3.5" /></Button>
        {errors[index] && <p className="text-xs text-destructive sm:col-span-2">{errors[index]}</p>}
      </div>)}
      {rows.length < MAX_CUSTOM_POD_LABELS && <Button type="button" variant="secondary" size="sm" onClick={() => onChange([...rows, { key: "", value: "" }])}><Plus className="mr-1 h-3.5 w-3.5" /> Add label</Button>}
    </div>
  </Field>;
}
