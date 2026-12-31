import React, { useEffect } from "react";
import { api } from "../../lib/api";
import { chatLimits, chatLimitsForm, chatLimitsPayload, validHistoryDays, validMessagesBetweenAgents } from "../../lib/chat.js";
import { DOCS } from "../../lib/docsLinks";
import { Card } from "../ui/card";
import { Input } from "../ui/input";
import { SettingCard, SettingRow } from "./SettingCard";
import { TelegramSettingsCard } from "./TelegramSettingsCard";
import { useSettingForm } from "./useSettingForm";

export function ChatSettingsGroup({ chatStatus, onTelegramBotState }) {
  const form = useSettingForm({ historyDays: "" });
  const limits = useSettingForm({ maxRunsPerUser: "", maxRuns: "", messagesPerHour: "", runMinutes: "" });
  const betweenForm = useSettingForm({ messagesBetweenAgents: "" });
  const { load } = form;
  const { load: loadLimits } = limits;
  const { load: loadBetween } = betweenForm;
  const enabled = !!chatStatus?.enabled;
  const available = enabled && !!chatStatus?.available;
  useEffect(() => {
    if (!available) return;
    const settings = api.getChatSettings();
    load(settings.then((s) => ({ historyDays: String(s.historyDays) })));
    loadLimits(settings.then(chatLimitsForm));
    loadBetween(settings.then((s) => ({ messagesBetweenAgents: String(s.messagesBetweenAgents) })));
  }, [available, load, loadLimits, loadBetween]);

  if (!chatStatus) return <p className="text-sm text-muted-foreground">Loading…</p>;
  if (!enabled) {
    return (
      <Card className="p-4 text-sm">
        <strong>Chat is off.</strong> An administrator turns it on with <code className="text-xs bg-muted px-1 py-0.5 rounded">chat.enabled</code> in the Helm chart.{" "}
        <a href={DOCS.installPage} target="_blank" rel="noopener" className="text-accent underline">Install docs</a>
      </Card>
    );
  }
  if (!available) {
    return <Card className="p-4 text-sm"><strong>Chat isn't available right now.</strong> {chatStatus.reason} The settings appear when it's back.</Card>;
  }

  const valid = validHistoryDays(form.value.historyDays);
  const save = () => form.save(async (value) => {
    const s = await api.setChatSettings({ historyDays: Number(value.historyDays) });
    return { historyDays: String(s.historyDays) };
  });
  const limitError = (field) => chatLimits[field].error(limits.value[field]);
  const saveLimits = () => limits.save(async (value) => chatLimitsForm(await api.setChatSettings(chatLimitsPayload(value))));
  return (
    <>
      <SettingCard id="chat-history" title="Chat history" help="Conversations, questions, answers and notes on the Chat page." form={form} onSave={save} saveDisabled={!valid}>
        <SettingRow label="Keep for" htmlFor="chat-history-days" help="Days, 1 to 3650. Older entries are deleted once an hour. Open questions, and answers that haven't reached the agent, are kept.">
          <Input id="chat-history-days" type="number" min="1" max="3650" className="max-w-[10rem]" value={form.value.historyDays}
            onChange={(e) => form.update({ historyDays: e.target.value })} />
          {!valid && <p role="alert" className="mt-2 text-sm text-destructive">Enter a whole number from 1 to 3650.</p>}
        </SettingRow>
      </SettingCard>
      <SettingCard id="chat-limits" title="Limits for conversations" help="They keep one user from using the whole cluster or the model budget." form={limits} onSave={saveLimits} saveDisabled={Object.keys(chatLimits).some(limitError)}>
        {Object.entries(chatLimits).map(([field, { label, help }]) => (
          <SettingRow key={field} label={label} help={help} htmlFor={`chat-${field}`}>
            <Input id={`chat-${field}`} inputMode="numeric" className="max-w-[10rem]" placeholder={field === "maxRuns" ? "No limit" : undefined} value={limits.value[field]}
              onChange={(e) => limits.update((v) => ({ ...v, [field]: e.target.value.trim() }))} />
            {limitError(field) && <p role="alert" className="mt-2 text-sm text-destructive">{limitError(field)}</p>}
          </SettingRow>
        ))}
      </SettingCard>
      <TelegramSettingsCard onBotState={onTelegramBotState} />
      {/* Messages between two agents before a pause (#1336 part E) */}
      <SettingCard id="chat-between" title="Messages between two agents" help="When two agents of a team reach this limit, they pause until you continue them." form={betweenForm} onSave={() => betweenForm.save(async (value) => {
        const s = await api.setChatSettings({ messagesBetweenAgents: Number(value.messagesBetweenAgents) });
        return { messagesBetweenAgents: String(s.messagesBetweenAgents) };
      })} saveDisabled={!validMessagesBetweenAgents(betweenForm.value.messagesBetweenAgents)}>
        <SettingRow label="Pause after" htmlFor="chat-messages-between" help="Messages, 2 to 1000. Counted over all their conversations, in both directions.">
          <Input id="chat-messages-between" type="number" min="2" max="1000" className="max-w-[10rem]" value={betweenForm.value.messagesBetweenAgents}
            onChange={(e) => betweenForm.update({ messagesBetweenAgents: e.target.value })} />
          {!validMessagesBetweenAgents(betweenForm.value.messagesBetweenAgents) && <p role="alert" className="mt-2 text-sm text-destructive">Enter a whole number from 2 to 1000.</p>}
        </SettingRow>
      </SettingCard>
    </>
  );
}
