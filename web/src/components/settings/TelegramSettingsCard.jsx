import React, { useCallback, useEffect, useState } from "react";
import { api } from "../../lib/api";
import { BOT_POLL_MAX, BOT_POLL_MS, botState } from "../../lib/chatTelegram.js";
import { Button } from "../ui/button";
import { ConfirmDialog } from "../ui/confirm-dialog";
import { Input } from "../ui/input";
import { CardBody, SettingCard, SettingRow, StatusBadge } from "./SettingCard";

// The install's Telegram bot. The token goes to the server once and is never
// read back; the field is emptied when it's saved.
export function TelegramSettingsCard({ onBotState }) {
  const [bot, setBot] = useState(null);
  const [loadError, setLoadError] = useState("");
  const [token, setToken] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [replacing, setReplacing] = useState(false);
  const [confirm, setConfirm] = useState(""); // "replace" or "remove"
  const [polls, setPolls] = useState(0);

  const load = useCallback(async () => {
    try { setBot(await api.getTelegramSettings()); setLoadError(""); } catch (err) { setLoadError(err.message); }
  }, []);
  useEffect(() => { load(); }, [load]);
  useEffect(() => {
    onBotState?.(!bot ? "unknown" : !bot.configured ? "not configured" : ["starting", "connected", "error"].includes(bot.state) ? bot.state : "unknown");
  }, [bot, onBotState]);
  const starting = bot?.state === "starting";
  useEffect(() => {
    if (!starting || polls >= BOT_POLL_MAX) return undefined;
    const timer = setTimeout(async () => { await load(); setPolls((n) => n + 1); }, BOT_POLL_MS);
    return () => clearTimeout(timer);
  }, [starting, polls, load]);

  const store = async () => {
    await api.setTelegramSettings({ token: token.trim() });
    setToken("");
    setReplacing(false);
    setPolls(0);
    await load();
  };
  const save = async () => {
    setSaving(true);
    setError("");
    try { await store(); } catch (err) { setError(err.message); } finally { setSaving(false); }
  };
  const remove = async () => { await api.deleteTelegramSettings(); setPolls(0); await load(); };

  if (!bot) {
    return (
      <SettingCard id="chat-telegram" title="Telegram">
        <CardBody>{loadError ? <p role="alert" className="text-sm text-destructive">{loadError}</p> : <p className="text-sm text-muted-foreground">Loading…</p>}</CardBody>
      </SettingCard>
    );
  }
  const { label, tone } = botState(bot.state);
  const field = (
    <SettingRow label="Bot token" htmlFor="telegram-token" help="Use a bot only for AgentHive: two programs can't read the same bot's messages.">
      <div className="flex flex-wrap items-center gap-2">
        <Input id="telegram-token" type="password" autoComplete="off" spellCheck={false} className="max-w-[22rem]" value={token} onChange={(e) => setToken(e.target.value)} />
        <Button type="button" disabled={saving || !token.trim()} onClick={() => (bot.configured ? setConfirm("replace") : save())}>{saving ? "Saving…" : "Save"}</Button>
        {bot.configured && <Button type="button" variant="ghost" onClick={() => { setReplacing(false); setToken(""); }}>Cancel</Button>}
      </div>
      {error && <p role="alert" className="mt-2 text-sm text-destructive">{error}</p>}
    </SettingRow>
  );
  return (
    <>
      <SettingCard id="chat-telegram" title="Telegram" badge={bot.configured && <StatusBadge tone={tone}>{label}</StatusBadge>}
        help="One bot for the install. Users connect their own account on the Chat page. There, they answer their agents' questions and give them work.">
        {!bot.configured && (
          <CardBody>
            <ol className="list-inside list-decimal space-y-1 text-sm text-muted-foreground">
              <li>In Telegram, write to @BotFather and create a bot.</li>
              <li>Copy the token it gives you.</li>
              <li>Paste the token here.</li>
            </ol>
          </CardBody>
        )}
        {bot.configured && (
          <SettingRow label="Bot" help={loadError && `The state can't be read right now: ${loadError}`}>
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <span className="mr-2">{bot.botUsername ? `@${bot.botUsername}` : "Not known yet"}</span>
              {!replacing && <Button type="button" variant="secondary" size="sm" onClick={() => { setError(""); setReplacing(true); }}>Replace token</Button>}
              <Button type="button" variant="ghost" size="sm" onClick={() => setConfirm("remove")}>Remove</Button>
            </div>
            {starting && <p className="mt-2 text-sm text-muted-foreground">Connecting. This can take up to 2 minutes.</p>}
            {bot.error && <p role="alert" className="mt-2 text-sm text-destructive">{bot.error}</p>}
          </SettingRow>
        )}
        {(!bot.configured || replacing) && field}
      </SettingCard>
      <ConfirmDialog
        open={confirm === "replace"}
        onOpenChange={(open) => !open && setConfirm("")}
        title="Replace the bot token?"
        description="If the token belongs to another bot, all users are disconnected and have to connect again."
        confirmLabel="Replace"
        onConfirm={store}
      />
      <ConfirmDialog
        open={confirm === "remove"}
        onOpenChange={(open) => !open && setConfirm("")}
        title="Remove the Telegram bot?"
        description="All users are disconnected. Questions still appear on the Chat page."
        confirmLabel="Remove"
        onConfirm={remove}
      />
    </>
  );
}
