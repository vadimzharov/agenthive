import React, { useState } from "react";
import { Button } from "../ui/button";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "../ui/dialog";

export function TeamDeleteDialog({ team, onConfirm, onClose }) {
  const [confirmText, setConfirmText] = useState("");
  const [loading, setLoading] = useState(false);

  const agentNames = team?.agents?.map((a) => a.agentName).filter(Boolean) || [];
  const agentCount = agentNames.length;

  const handleDelete = async () => {
    if (confirmText !== team?.name) return;
    setLoading(true);
    try {
      await onConfirm();
    } finally {
      setLoading(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="max-w-[500px]">
        <DialogHeader>
          <DialogTitle>Delete team {team?.name}?</DialogTitle>
          <p className="text-sm text-muted-foreground">
            Its {agentCount} agent{agentCount !== 1 ? "s" : ""} aren't deleted.
          </p>
        </DialogHeader>

        <ul className="space-y-2 text-sm text-muted-foreground mb-4 pl-5">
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

        <div className="mb-4">
          <label htmlFor="team-delete-confirm" className="text-sm">
            Type <strong>{team?.name}</strong> to confirm:
          </label>
          <input
            id="team-delete-confirm"
            type="text"
            value={confirmText}
            onChange={(e) => setConfirmText(e.target.value)}
            className="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm"
            aria-label="Type team name to confirm"
          />
        </div>

        <div className="flex justify-end gap-3">
          <Button variant="ghost" onClick={onClose} disabled={loading}>Cancel</Button>
          <Button
            variant="destructive"
            onClick={handleDelete}
            disabled={loading || confirmText !== team?.name}
            className="min-h-10"
          >
            {loading ? "Deleting…" : "Delete team"}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
