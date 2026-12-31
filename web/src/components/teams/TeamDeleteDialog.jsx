import React, { useState } from "react";
import { Button } from "../ui/button";
import { Dialog, DialogContent, DialogHeader, DialogBody, DialogFooter } from "../ui/dialog";
import { Input } from "../ui/input";

export function TeamDeleteDialog({ team, onConfirm, onClose }) {
  const [confirmText, setConfirmText] = useState("");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  const agentNames = team?.agents?.map((a) => a.agentName).filter(Boolean) || [];
  const agentCount = agentNames.length;

  const handleDelete = async () => {
    if (confirmText !== team?.name) return;
    setLoading(true);
    setError("");
    try {
      await onConfirm();
    } catch (err) {
      setError(err.message);
    } finally {
      setLoading(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-[500px]">
        <DialogHeader
          title={`Delete team ${team?.name}?`}
          description={`Its ${agentCount} agent${agentCount !== 1 ? "s" : ""} aren't deleted.`}
        />

        <DialogBody>
          <ul className="space-y-2 text-sm text-muted-foreground pl-5">
            <li>
              {agentNames.join(", ")} can't ask each other anymore.
            </li>
            <li>
              <strong>Conversations</strong> between them are closed. You can still read them.
            </li>
            <li>
              Your own conversations with them go on.
            </li>
          </ul>

          <div className="mt-4">
            <label htmlFor="team-delete-confirm" className="block text-sm mb-1">
              Type <strong>{team?.name}</strong> to confirm:
            </label>
            <Input
              id="team-delete-confirm"
              value={confirmText}
              onChange={(e) => setConfirmText(e.target.value)}
              aria-label="Type team name to confirm"
            />
          </div>
        </DialogBody>

        <DialogFooter>
          {error && <p className="text-sm text-red-400 mb-2">{error}</p>}
          <Button variant="ghost" onClick={onClose} disabled={loading}>Cancel</Button>
          <Button
            variant="destructive"
            onClick={handleDelete}
            disabled={loading || confirmText !== team?.name}
            className="min-h-10"
          >
            {loading ? "Deleting…" : "Delete team"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
