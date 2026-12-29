import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { DOCS } from "../../lib/docsLinks";
import { Card } from "../ui/card";
import { CardBody, SettingCard, StatusBadge } from "./SettingCard";
import { useSettingForm } from "./useSettingForm";

export function ChatSettingsGroup({ chatStatus }) {
  const form = useSettingForm({ historyDays: 90, valid: true });
  const [error, setError] = useState("");

  useEffect(() => {
    if (!chatStatus?.enabled) return;
    form.load(api.getChatSettings().then((s) => s));
  }, [chatStatus?.enabled]);

  const save = () => form.save(async (value) => {
    const result = await api.setChatSettings({ historyDays: value.historyDays });
    return result;
  });

  const chatOn = chatStatus?.enabled && chatStatus?.available;
  const chatEnabled = chatStatus?.enabled;

  return <>
    {chatEnabled ? (
      <SettingCard id="chat-history" title="Chat history" badge={chatOn
        ? <StatusBadge tone="ok">On</StatusBadge>
        : <StatusBadge tone="warn">Unavailable</StatusBadge>}
        help="Questions and answers are kept for this many days. Older entries are deleted hourly.">
        <CardBody>
          {!chatOn && chatEnabled && (
            <p className="text-sm text-amber-400 mb-3">{chatStatus?.reason || "Chat service is not reachable right now."}</p>
          )}
          <div className="flex items-center gap-3">
            <label className="text-sm text-muted-foreground">Keep for</label>
            <input
              type="number"
              min={1}
              max={3650}
              value={form.value.historyDays}
              disabled={form.loading || form.saving || !chatOn}
              onChange={(e) => form.update({ ...form.value, historyDays: parseInt(e.target.value, 10) || 1 })}
              className="w-20 h-9 rounded-md border border-border bg-background px-2 text-sm"
            />
            <span className="text-sm">days</span>
          </div>
          {form.error && <p role="alert" className="mt-2 text-sm text-destructive">{form.error}</p>}
          {error && <p role="alert" className="mt-2 text-sm text-destructive">{error}</p>}
        </CardBody>
      </SettingCard>
    ) : (
      <Card className="p-4 text-sm">
        <strong>Chat is off.</strong> An administrator turns it on with <code className="text-xs bg-muted px-1 py-0.5 rounded">chat.enabled</code> in the Helm chart.{" "}
        <a href={DOCS.installPage} target="_blank" rel="noopener" className="text-accent underline">Install docs</a>
      </Card>
    )}
  </>;
}
