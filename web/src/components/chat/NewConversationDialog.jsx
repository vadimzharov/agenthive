import React, { useEffect, useState } from "react";
import { Send } from "lucide-react";
import { Button } from "../ui/button.jsx";
import { Textarea } from "../ui/input.jsx";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "../ui/dialog.jsx";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../ui/select.jsx";

const usable = (agent) => agent.exists && agent.hasChat && !agent.stopped;
const note = (agent) => (!agent.hasChat ? ": Chat isn't added" : agent.stopped ? ": stopped" : agent.busy ? " (busy, your message waits)" : "");

// The text stays when the dialog is closed or the message is refused.
export function NewConversationDialog({ open, agents, agentId, text, onText, onClose, onCreate }) {
  const [chosen, setChosen] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  useEffect(() => { if (open) { setChosen(agentId); setError(""); } }, [open, agentId]);
  const listed = agents.filter((agent) => agent.exists);
  const selected = listed.find((agent) => agent.id === chosen && usable(agent)) || (chosen ? null : listed.find(usable));

  async function submit(event) {
    event?.preventDefault();
    if (!selected || !text.trim() || pending) return;
    setPending(true);
    setError("");
    try {
      await onCreate(selected.id, text.trim());
    } catch (err) {
      setError(err.message);
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !next && !pending && onClose()}>
      <DialogContent>
        <form onSubmit={submit} className="flex min-h-0 flex-col">
          <DialogHeader title="New conversation" description="Give an agent something to do, without opening its terminal." />
          <DialogBody>
            <div className="space-y-4">
              <div className="space-y-1.5">
                <label htmlFor="chat-new-agent" className="text-sm font-medium">Agent</label>
                <Select value={selected?.id || ""} onValueChange={setChosen}>
                  <SelectTrigger id="chat-new-agent" className="min-h-10"><SelectValue placeholder="Choose an agent" /></SelectTrigger>
                  <SelectContent>
                    {listed.map((agent) => <SelectItem key={agent.id} value={agent.id} disabled={!usable(agent)}>{agent.name}{note(agent)}</SelectItem>)}
                  </SelectContent>
                </Select>
                {listed.find((agent) => agent.id === chosen)?.stopped && <p className="text-xs text-muted-foreground">This agent is stopped. Chat never starts an agent by itself.</p>}
              </div>
              <div className="space-y-1.5">
                <label htmlFor="chat-new-message" className="text-sm font-medium">Message</label>
                <Textarea id="chat-new-message" rows={5} autoFocus value={text} onChange={(e) => onText(e.target.value)} onKeyDown={(e) => { if ((e.ctrlKey || e.metaKey) && e.key === "Enter") submit(e); }} className="resize-y font-sans" />
              </div>
              <p className="rounded-md border border-sky-500/40 bg-sky-500/5 p-3 text-sm leading-relaxed"><strong>This is a separate session.</strong> The agent sees the same workspace, but doesn&apos;t know what you did in its open terminal. It works without asking for permissions, like a task.</p>
              {error && <p role="alert" className="rounded-md border border-destructive/50 px-3 py-2 text-sm text-destructive">{error}</p>}
            </div>
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" className="min-h-10" onClick={onClose} disabled={pending}>Cancel</Button>
            <Button type="submit" className="min-h-10 gap-1.5" disabled={pending || !selected || !text.trim()}><Send className="h-4 w-4" />{pending ? "Sending…" : "Send"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
