import React, { useEffect, useState } from "react";
import { Button } from "./ui/button";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "./ui/dialog";
import { Textarea } from "./ui/input";
import { api } from "../lib/api";
import { rerunPayload } from "../lib/rerun.js";

export function RerunDialog({ instance, open, onOpenChange, onRerun }) {
  const [instructions, setInstructions] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  // Prefill once per opening. Not on every instance refresh: the instance
  // object is replaced on each poll, which would overwrite what the user
  // is typing.
  useEffect(() => {
    if (open) {
      setInstructions(instance?.spec.taskInstructions || "");
      setError("");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, instance?.spec.id]);

  async function handleRerun() {
    setPending(true);
    setError("");
    try {
      const payload = rerunPayload(instance?.spec.taskInstructions, instructions);
      await api.rerunInstance(instance.spec.id, payload);
      onOpenChange(false);
      onRerun?.();
    } catch (err) {
      setError(err.message);
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(value) => !pending && onOpenChange(value)}>
      <DialogContent>
        <DialogHeader title={instance ? `Re-run "${instance.spec.name}"?` : "Re-run task?"} />
        <DialogBody>
          <p className="mb-3 text-sm text-muted-foreground">
            The workspace is kept as-is. The agent starts fresh with no conversation history.
          </p>
          <label className="mb-1 block text-sm font-medium" htmlFor="rerun-instructions">Task instructions</label>
          <Textarea
            id="rerun-instructions"
            rows={8}
            value={instructions}
            onChange={(event) => setInstructions(event.target.value)}
            disabled={pending}
          />
          {error && <p className="mt-2 text-sm text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={pending}>
            Cancel
          </Button>
          <Button type="button" onClick={handleRerun} disabled={pending}>
            {pending ? "Re-running…" : "Re-run"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
