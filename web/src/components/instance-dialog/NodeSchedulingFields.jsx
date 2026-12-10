import React from "react";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../ui/select";
import { Field } from "../ui/label";
import { HintButton } from "./HintButton";
import { MAX_NODE_SCHEDULING_ROWS } from "./nodeScheduling.js";

export function NodeSchedulingFields({ nodeSelectorRows = [], tolerations = [], onChange }) {
  const updateSelector = (index, field, value) => onChange({ nodeSelectorRows: nodeSelectorRows.map((row, i) => i === index ? { ...row, [field]: value } : row) });
  const updateToleration = (index, field, value) => onChange({ tolerations: tolerations.map((row, i) => i === index ? { ...row, [field]: value, ...(field === "operator" && value === "Exists" ? { value: "" } : {}), ...(field === "effect" && value !== "NoExecute" ? { tolerationSeconds: "" } : {}) } : row) });
  return <div className="mt-4 space-y-5 border-t border-border pt-4">
    <Field label={<span className="flex items-center gap-1">Node selector <HintButton tip="nodeSelector" /></span>} hint="Match agent pods to nodes with these labels.">
      <div className="space-y-2">
        {nodeSelectorRows.map((row, index) => <div key={`selector-${index}`} className="flex gap-2">
          <Input aria-label={`Node selector ${index + 1} key`} placeholder="label key" value={row.key} onChange={(event) => updateSelector(index, "key", event.target.value)} />
          <Input aria-label={`Node selector ${index + 1} value`} placeholder="label value" value={row.value} onChange={(event) => updateSelector(index, "value", event.target.value)} />
          <Button type="button" variant="secondary" size="sm" aria-label={`Remove node selector ${index + 1}`} onClick={() => onChange({ nodeSelectorRows: nodeSelectorRows.filter((_, i) => i !== index) })}><Trash2 className="h-3.5 w-3.5" /></Button>
        </div>)}
        {nodeSelectorRows.length < MAX_NODE_SCHEDULING_ROWS && <Button type="button" variant="secondary" size="sm" onClick={() => onChange({ nodeSelectorRows: [...nodeSelectorRows, { key: "", value: "" }] })}><Plus className="mr-1 h-3.5 w-3.5" /> Add selector</Button>}
      </div>
    </Field>
    <Field label={<span className="flex items-center gap-1">Tolerations <HintButton tip="tolerations" /></span>} hint="Allow agent pods onto nodes with matching taints.">
      <div className="space-y-2">
        {tolerations.map((row, index) => <div key={`toleration-${index}`} className="grid grid-cols-1 gap-2 rounded-md border border-border p-2 sm:grid-cols-2">
          <Input aria-label={`Toleration ${index + 1} key`} placeholder="taint key (empty with Exists)" value={row.key} onChange={(event) => updateToleration(index, "key", event.target.value)} />
          <Select value={row.operator || "Equal"} onValueChange={(value) => updateToleration(index, "operator", value)}><SelectTrigger aria-label={`Toleration ${index + 1} operator`}><SelectValue /></SelectTrigger><SelectContent><SelectItem value="Equal">Equal</SelectItem><SelectItem value="Exists">Exists</SelectItem></SelectContent></Select>
          <Input aria-label={`Toleration ${index + 1} value`} placeholder="value" value={row.value} disabled={row.operator === "Exists"} onChange={(event) => updateToleration(index, "value", event.target.value)} />
          <Select value={row.effect || "Any effect"} onValueChange={(value) => updateToleration(index, "effect", value === "Any effect" ? "" : value)}><SelectTrigger aria-label={`Toleration ${index + 1} effect`}><SelectValue /></SelectTrigger><SelectContent><SelectItem value="Any effect">Any effect</SelectItem><SelectItem value="NoSchedule">NoSchedule</SelectItem><SelectItem value="PreferNoSchedule">PreferNoSchedule</SelectItem><SelectItem value="NoExecute">NoExecute</SelectItem></SelectContent></Select>
          {row.effect === "NoExecute" && <Input aria-label={`Toleration ${index + 1} seconds`} type="number" min="0" placeholder="Toleration seconds (optional)" value={row.tolerationSeconds} onChange={(event) => updateToleration(index, "tolerationSeconds", event.target.value)} />}
          <Button type="button" variant="secondary" size="sm" className="justify-self-start" aria-label={`Remove toleration ${index + 1}`} onClick={() => onChange({ tolerations: tolerations.filter((_, i) => i !== index) })}><Trash2 className="mr-1 h-3.5 w-3.5" /> Remove</Button>
        </div>)}
        {tolerations.length < MAX_NODE_SCHEDULING_ROWS && <Button type="button" variant="secondary" size="sm" onClick={() => onChange({ tolerations: [...tolerations, { key: "", operator: "Equal", value: "", effect: "", tolerationSeconds: "" }] })}><Plus className="mr-1 h-3.5 w-3.5" /> Add toleration</Button>}
      </div>
    </Field>
  </div>;
}
