import React, { useEffect } from "react";
import { Plus, Trash2 } from "lucide-react";
import { Table, Thead, Th, Tbody, Tr, Td } from "../ui/table";
import { Input, Textarea } from "../ui/input";
import { Button } from "../ui/button";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "../ui/select";
import { api } from "../../lib/api";
import { RESOURCE_FIELDS, resourceTileRows, resourceTileSavePayload } from "../../lib/agentResourceDefaults";
import { SettingCard, SettingRow, CardBody } from "./SettingCard";
import { useSettingForm } from "./useSettingForm";

export function AgentDefaultsGroup() {
  return <>
    <AgentImagesCard />
    <AgentResourcesCard />
    <LLMEndpointsCard />
    <TaskHandoffCard />
  </>;
}

function AgentImagesCard() {
  const form = useSettingForm([]);
  useEffect(() => { form.load(api.getAgentDefaults()); }, []);
  const updateRow = (agentType, field, value) => form.update((rs) => rs.map((r) => (r.agentType === agentType ? { ...r, [field]: value } : r)));
  const save = () => form.save(async (rows) => {
    const trimmed = rows.map((r) => ({ ...r, repository: r.repository.trim(), tag: r.tag.trim() }));
    await api.setAgentDefaults(trimmed.map((r) => ({ agentType: r.agentType, repository: r.repository, tag: r.tag })));
    return trimmed;
  });
  return <SettingCard id="agent-images" title="Agent images" help="Used when the create form's image fields are blank. Doesn't change agents already created." form={form} onSave={save}>
    <CardBody>
      <Table>
        <Thead><Tr><Th>Agent</Th><Th>Repository</Th><Th>Tag</Th></Tr></Thead>
        <Tbody>{form.value.map((r) => <Tr key={r.agentType}>
          <Td className="whitespace-nowrap font-medium">{r.displayName}</Td>
          <Td><Input aria-label={`${r.displayName} repository`} value={r.repository} onChange={(e) => updateRow(r.agentType, "repository", e.target.value)} /></Td>
          <Td><Input aria-label={`${r.displayName} tag`} value={r.tag} onChange={(e) => updateRow(r.agentType, "tag", e.target.value)} /></Td>
        </Tr>)}</Tbody>
      </Table>
    </CardBody>
  </SettingCard>;
}

// CPU and memory per agent definition; a deleted definition's row can only
// be removed (an immediate action, not part of Save).
function AgentResourcesCard() {
  const form = useSettingForm([]);
  useEffect(() => { form.load(api.getAgentResourceDefaults().then(resourceTileRows)); }, []);
  const updateRow = (agentType, field, value) => form.update((rs) => rs.map((r) => (r.agentType === agentType ? { ...r, values: { ...r.values, [field]: value } } : r)));
  const save = () => form.save(async (rows) => { await api.setAgentResourceDefaults(resourceTileSavePayload(rows)); });
  async function removeOrphan(agentType) {
    form.setError("");
    try {
      await api.setAgentResourceDefaults([{ agentType, remove: true }]);
      form.commit((rows) => rows.filter((r) => r.agentType !== agentType));
    } catch (err) { form.setError(err.message); }
  }
  return <SettingCard id="agent-resources" title="Agent resources" help="New agents get these. Existing agents follow them after you clear their own values and restart them." form={form} onSave={save}>
    <CardBody>
      <Table>
        <Thead><Tr><Th>Agent</Th>{RESOURCE_FIELDS.map((f) => <Th key={f.key}>{f.label}</Th>)}<Th /></Tr></Thead>
        <Tbody>{form.value.map((r) => <Tr key={r.agentType}>
          <Td className="whitespace-nowrap font-medium">{r.displayName}{r.orphan && <span className="ml-2 text-xs text-muted-foreground">Deleted definition</span>}</Td>
          {RESOURCE_FIELDS.map((f) => <Td key={f.key}><Input aria-label={`${r.displayName} ${f.label}`} disabled={r.orphan} placeholder={r.placeholders[f.key]} value={r.values[f.key]} onChange={(e) => updateRow(r.agentType, f.key, e.target.value)} /></Td>)}
          <Td>{r.orphan && <Button variant="secondary" size="sm" onClick={() => removeOrphan(r.agentType)}>Remove</Button>}</Td>
        </Tr>)}</Tbody>
      </Table>
    </CardBody>
  </SettingCard>;
}

// Rows carry a `modelsText` scratch field (the textarea's raw text) next to
// the `models` array the API returns.
const modelsOf = (e) => (e.modelsText ?? (e.models || []).join("\n")).split("\n").map((m) => m.trim()).filter(Boolean);

function LLMEndpointsCard() {
  const form = useSettingForm([]);
  useEffect(() => { form.load(api.getLLMEndpoints()); }, []);
  const update = (i, field, value) => form.update((rows) => rows.map((r, idx) => (idx === i ? { ...r, [field]: value } : r)));
  const save = () => form.save((endpoints) => api.setLLMEndpoints(endpoints.map((e) => ({ name: e.name.trim(), baseUrl: e.baseUrl.trim(), models: modelsOf(e) }))));
  return <SettingCard id="llm-endpoints" title="LLM gateway endpoints" help={<>Offered as a drop-down in the create form. The API key isn't stored here: it reaches each agent as an attached env credential (<code>LLM_API_KEY</code> for opencode and Codex, <code>ANTHROPIC_API_KEY</code> for Claude Code).</>} form={form} onSave={save}>
    <CardBody className="space-y-4">
      {form.value.length === 0 && <p className="text-sm text-muted-foreground">No endpoints yet.</p>}
      {form.value.length > 0 && <div className="hidden gap-3 text-xs font-medium text-muted-foreground sm:grid sm:grid-cols-[1fr_1.5fr_1.5fr_auto]"><span>Name</span><span>Base URL</span><span>Models, one per line (Claude Code uses the first)</span><span className="w-9" /></div>}
      {form.value.map((e, i) => <div key={i} className="grid grid-cols-1 items-start gap-3 sm:grid-cols-[1fr_1.5fr_1.5fr_auto]">
        <Input aria-label="Name" value={e.name} onChange={(ev) => update(i, "name", ev.target.value)} placeholder="team-proxy" />
        <Input aria-label="Base URL" value={e.baseUrl} onChange={(ev) => update(i, "baseUrl", ev.target.value)} placeholder="https://llm-gateway.example.com/v1" />
        <Textarea aria-label="Models" rows={2} value={e.modelsText ?? (e.models || []).join("\n")} onChange={(ev) => update(i, "modelsText", ev.target.value)} placeholder={"gpt-4o\nclaude-sonnet-5"} />
        <Button variant="ghost" size="icon" onClick={() => form.update((rows) => rows.filter((_, idx) => idx !== i))} title="Remove endpoint" aria-label="Remove endpoint"><Trash2 className="h-3.5 w-3.5" /></Button>
      </div>)}
      <Button variant="secondary" size="sm" onClick={() => form.update((rows) => [...rows, { name: "", baseUrl: "", models: [] }])}><Plus className="h-4 w-4" /> Add endpoint</Button>
    </CardBody>
  </SettingCard>;
}

function TaskHandoffCard() {
  const form = useSettingForm(8192);
  useEffect(() => { form.load(api.getTaskHandoffSettings().then((v) => v.maxBytes)); }, []);
  const save = () => form.save(async (maxBytes) => (await api.setTaskHandoffSettings(Number(maxBytes))).maxBytes);
  return <SettingCard id="task-handoff" title="Task handoff size" form={form} onSave={save}>
    <SettingRow label="Largest handoff" help="Largest Markdown handoff a task agent can return. Applies to tasks started afterward.">
      <Select value={String(form.value)} onValueChange={(v) => form.update(Number(v))}>
        <SelectTrigger className="max-w-[12rem]" aria-label="Largest handoff"><SelectValue /></SelectTrigger>
        <SelectContent><SelectItem value="8192">8 KiB</SelectItem><SelectItem value="16384">16 KiB</SelectItem></SelectContent>
      </Select>
    </SettingRow>
  </SettingCard>;
}
