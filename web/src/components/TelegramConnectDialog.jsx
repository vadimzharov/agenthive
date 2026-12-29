import React, { useEffect, useState } from "react";
import { Copy, ExternalLink } from "lucide-react";
import { api } from "../lib/api.js";
import { LINK_POLL_MS, dialogStep, formatSeconds, secondsLeft, telegramChannel } from "../lib/chatTelegram.js";
import { Button } from "./ui/button.jsx";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "./ui/dialog.jsx";

const TITLES = { linked: "Telegram", blocked: "Telegram" };

// Mounted only while it's open, so a code never outlives the dialog.
// `channel` is the Telegram entry of GET /api/chat/channels; onChannel gets a
// newer one after the account is linked or unlinked.
export function TelegramConnectDialog({ channel, onChannel, onClose }) {
  const [code, setCode] = useState(null);
  const [now, setNow] = useState(Date.now());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState("");
  const [asking, setAsking] = useState(false); // "Disconnect?"
  const step = dialogStep(channel, code, now);
  const waiting = step === "code";

  useEffect(() => {
    if (!waiting) return undefined;
    const clock = setInterval(() => setNow(Date.now()), 1000);
    let active = true;
    const poll = setInterval(async () => {
      try {
        const fresh = telegramChannel(await api.getChatChannels());
        if (active && fresh?.linked) onChannel(fresh);
      } catch {
        // Ask again in 3 seconds; the code stays valid.
      }
    }, LINK_POLL_MS);
    return () => { active = false; clearInterval(clock); clearInterval(poll); };
  }, [waiting, onChannel]);

  const run = async (fn) => {
    setBusy(true);
    setError("");
    try { await fn(); } catch (err) { setError(err.message); } finally { setBusy(false); }
  };
  const createCode = () => run(async () => {
    const next = await api.createTelegramLinkCode();
    setCopied("");
    setNow(Date.now());
    setCode(next);
  });
  const disconnect = () => run(async () => {
    await api.deleteTelegramLink();
    setAsking(false);
    setCode(null);
    onChannel({ ...channel, linked: false, blocked: false, displayName: "", linkedAt: "" });
  });
  const copy = async () => {
    try { await navigator.clipboard.writeText(code.code); setCopied("Copied"); } catch { setCopied("Select the code and copy it"); }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent>
        <DialogHeader title={TITLES[step] || "Connect Telegram"} />
        <DialogBody>
          <div className="space-y-4 text-sm">
            <p role="status" className={step === "linked" ? "font-medium" : "sr-only"}>
              {step === "linked" ? `Connected as ${channel.displayName}` : ""}
            </p>
            {step === "linked" && (
              <p className="text-muted-foreground">
                Your agents' questions go to this account{channel.linkedAt ? `, since ${new Date(channel.linkedAt).toLocaleString()}` : ""}. Use Telegram's Reply to answer one.
              </p>
            )}
            {step === "blocked" && <p>You've blocked the bot in Telegram. Send it a message to get questions again.</p>}
            {step === "start" && (
              <p>Get your agents' questions in Telegram and answer them there. Anyone with this Telegram account can then answer your agents.</p>
            )}
            {step === "expired" && <p className="text-amber-400">This code has expired.</p>}
            {step === "code" && (
              <>
                <a href={code.url} target="_blank" rel="noopener noreferrer" className="inline-flex min-h-[40px] items-center gap-2 font-medium text-accent hover:underline">
                  <ExternalLink className="h-4 w-4" /> Open Telegram
                </a>
                <p className="text-muted-foreground">Or send this code to @{code.botUsername}:</p>
                <div className="flex flex-wrap items-center gap-2">
                  <code className="select-all break-all rounded-md border border-border bg-muted px-3 py-2 font-mono">{code.code}</code>
                  <Button type="button" variant="secondary" className="min-h-[40px]" onClick={copy}><Copy className="h-3.5 w-3.5" /> Copy</Button>
                  <span role="status" className="text-xs text-muted-foreground">{copied}</span>
                </div>
                <p className="text-muted-foreground">Waiting for Telegram. The code is valid for {formatSeconds(secondsLeft(code, now))}.</p>
              </>
            )}
            {asking && <p>Disconnect {channel?.displayName || "this account"}? You'll get no more questions in Telegram. The web UI keeps them.</p>}
            {error && <p role="alert" className="text-destructive">{error}</p>}
          </div>
        </DialogBody>
        <DialogFooter>
          {asking ? (
            <>
              <Button type="button" variant="secondary" disabled={busy} onClick={() => setAsking(false)}>Cancel</Button>
              <Button type="button" variant="danger" disabled={busy} onClick={disconnect}>{busy ? "Disconnecting…" : "Disconnect"}</Button>
            </>
          ) : (
            <>
              {channel?.linked && <Button type="button" variant="danger" onClick={() => { setError(""); setAsking(true); }}>Disconnect…</Button>}
              <Button type="button" variant="secondary" disabled={busy} onClick={onClose}>Close</Button>
              {step === "start" && <Button type="button" disabled={busy} onClick={createCode}>{busy ? "Creating…" : "Create code"}</Button>}
              {step === "expired" && <Button type="button" disabled={busy} onClick={createCode}>{busy ? "Creating…" : "Create a new code"}</Button>}
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
