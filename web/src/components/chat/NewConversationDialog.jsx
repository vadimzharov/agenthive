import React, { useState } from "react";
import { Send } from "lucide-react";
import { Button } from "../ui/button.jsx";
import { Textarea } from "../ui/input.jsx";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "../ui/dialog.jsx";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../ui/select.jsx";

export function NewConversationDialog({ open, agents, onClose, onCreate }) {
  const [agentId, setAgentId] = useState("");
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const eligible = agents.filter((agent) => agent.hasChat && agent.persistent && !agent.deleted);
  const selected = eligible.find((agent) => agent.id === agentId) || eligible[0];

  React.useEffect(() => {
    if (open) { setError(""); setPending(false); }
  }, [open]);

  async function submit(event) {
    event.preventDefault();
    if (!selected || !text.trim() || pending) return;
    setPending(true);
    setError("");
    try {
      await onCreate(selected, text.trim());
      setText("");
      onClose();
    } catch (err) {
      setError(err.message || "Couldn't start the conversation.");
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !next && !pending && onClose()}>
      <DialogContent>
        <form onSubmit={submit}>
          <DialogHeader title="New conversation" description="Give an agent something to do, without opening its terminal." />
          <DialogBody>
            <div className="mb-4 space-y-2">
              <label htmlFor="chat-agent" className="text-sm font-medium">Agent</label>
              <Select value={selected?.id || ""} onValueChange={setAgentId}>
                <SelectTrigger id="chat-agent" className="min-h-10" aria-label="Agent"><SelectValue placeholder="Choose an agent" /></SelectTrigger>
                <SelectContent>
                  {agents.map((agent) => <SelectItem key={agent.id} value={agent.id} disabled={!agent.hasChat || !agent.persistent || agent.deleted}>
                    {agent.name}{!agent.persistent ? " (not persistent)" : agent.deleted ? " (deleted)" : !agent.hasChat ? " (Chat isn't added)" : agent.stopped ? " (stopped)" : agent.busy ? " (busy, your message waits)" : ""}
                  </SelectItem>)}
                </SelectContent>
              </Select>
              {selected?.stopped && <p className="text-xs text-muted-foreground">Chat never starts an agent by itself. Start it in AgentHive first.</p>}
            </div>
            <div className="mb-4 space-y-2">
              <label htmlFor="chat-first-message" className="text-sm font-medium">Message</label>
              <Textarea id="chat-first-message" rows={5} value={text} onChange={(event) => setText(event.target.value)} placeholder="What would you like the agent to do?" className="resize-y font-sans" />
            </div>
            <div className="rounded-md border border-sky-500/40 bg-sky-500/5 p-3 text-sm"><strong>This is a separate session.</strong> The agent sees the same workspace, but doesn't know what you did in its open terminal. It works without asking for permissions, like a task.</div>
            {error && <p role="alert" className="mt-3 rounded border border-destructive/50 p-2 text-sm text-destructive">{error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" className="min-h-10" onClick={onClose} disabled={pending}>Cancel</Button>
            <Button type="submit" className="min-h-10" disabled={pending || !selected || !text.trim()}><Send className="h-4 w-4" />{pending ? "Sending…" : "Send"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
