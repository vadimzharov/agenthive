import React, { useEffect } from "react";
import { api } from "../../lib/api";
import { validHistoryDays } from "../../lib/chat.js";
import { DOCS } from "../../lib/docsLinks";
import { Card } from "../ui/card";
import { Input } from "../ui/input";
import { SettingCard, SettingRow } from "./SettingCard";
import { TelegramSettingsCard } from "./TelegramSettingsCard";
import { useSettingForm } from "./useSettingForm";

export function ChatSettingsGroup({ chatStatus, onTelegramBotState }) {
  const form = useSettingForm({ historyDays: "" });
  const { load } = form;
  const enabled = !!chatStatus?.enabled;
  const available = enabled && !!chatStatus?.available;
  useEffect(() => {
    if (available) load(api.getChatSettings().then((s) => ({ historyDays: String(s.historyDays) })));
  }, [available, load]);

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
  return (
    <>
      <SettingCard id="chat-history" title="Chat history" help="Questions, answers and notes on the Chat page." form={form} onSave={save} saveDisabled={!valid}>
        <SettingRow label="Keep for" htmlFor="chat-history-days" help="Days, 1 to 3650. Older entries are deleted once an hour. Open questions, and answers that haven't reached the agent, are kept.">
          <Input id="chat-history-days" type="number" min="1" max="3650" className="max-w-[10rem]" value={form.value.historyDays}
            onChange={(e) => form.update({ historyDays: e.target.value })} />
          {!valid && <p role="alert" className="mt-2 text-sm text-destructive">Enter a whole number from 1 to 3650.</p>}
        </SettingRow>
      </SettingCard>
      <TelegramSettingsCard onBotState={onTelegramBotState} />
    </>
  );
}
