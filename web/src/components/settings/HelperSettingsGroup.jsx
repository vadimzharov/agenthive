import React, { useEffect, useRef, useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { CardBody, SettingCard } from "./SettingCard";
import { useSettingForm } from "./useSettingForm";
import { eligibleHelperAgents, helperCandidateReason, helperReasonSentence } from "./helperSettingsLogic.js";

export function HelperSettingsGroup() {
  const form = useSettingForm({ agentId: "", enabled: false, valid: true, reason: "" });
  const [allAgents, setAllAgents] = useState([]);
  const savedAgentId = useRef("");
  useEffect(() => {
    form.load(api.getHelperSettings().then((settings) => { savedAgentId.current = settings.agentId || ""; return settings; }));
    api.listInstances().then((list) => setAllAgents(list || [])).catch(() => setAllAgents([]));
  }, []);
  const save = () => form.save(async (value) => {
    const result = await api.setHelperSettings(value.agentId);
    window.dispatchEvent(new Event("helper-settings-saved"));
    return result;
  });
  const agents = eligibleHelperAgents(allAgents);
  const candidates = allAgents.filter((agent) => ["claude", "codex", "opencode", "pi"].includes(agent.spec?.agentType) && agent.spec?.mode !== "task");
  const selected = allAgents.find((agent) => agent.spec?.id === form.value.agentId);
  const selectedName = selected?.spec?.name || selected?.spec?.displayName || form.value.agentId;
  return <>
    <SettingCard id="helper-agent" title="Helper agent" help="Everyone who signs in can ask this agent questions with Ask helper. They don’t get access to the agent itself." form={form} onSave={save}>
      <CardBody className="space-y-3">
        <div className="flex flex-col gap-2 sm:flex-row">
          <select aria-label="Helper agent" value={form.value.agentId || ""} disabled={form.loading || form.saving} onChange={(event) => form.update({ ...form.value, agentId: event.target.value })} className="h-9 min-w-0 flex-1 rounded-md border border-border bg-background px-3 text-sm">
            <option value="">No helper selected</option>
            {form.value.agentId && !agents.some((agent) => agent.spec?.id === form.value.agentId) && <option value={form.value.agentId}>{selectedName} · unavailable</option>}
            {candidates.map((agent) => {
              const reason = helperCandidateReason(agent);
              return <option key={agent.spec.id} value={agent.spec.id} disabled={Boolean(reason)}>{agent.spec.name || agent.spec.id} · {agent.spec.agentType}{reason ? ` (${reason})` : ` · ${agent.phase || "unknown"}`}</option>;
            })}
          </select>
          {form.value.agentId && <Button type="button" variant="secondary" onClick={() => form.update({ ...form.value, agentId: "" })}>Turn off</Button>}
        </div>
        <p className="text-xs text-muted-foreground">Choose a persistent Claude Code, Codex, opencode or pi agent with the AgentHive docs capability. It cannot have AgentHive access or a Kubernetes sandbox. Each question uses the agent’s own model and credential. Answer speed depends on that model and how busy it is.</p>
        {form.value.agentId && form.value.agentId === savedAgentId.current && !form.value.valid && <p role="alert" className="rounded-md border border-destructive bg-destructive/10 p-3 text-sm"><strong>Can’t use {selectedName}:</strong> {helperReasonSentence(form.value.reason)}</p>}
        {form.error && <p role="alert" className="text-sm text-destructive">{form.error}</p>}
      </CardBody>
    </SettingCard>
    {!form.value.agentId && <Card className="p-4 text-sm"><strong>No helper yet?</strong> Create one from the built-in AgentHive helper template. <a href="/docs/admin/ask-helper/" target="_blank" rel="noopener" className="text-accent underline">Read the setup and privacy notes</a></Card>}
  </>;
}
