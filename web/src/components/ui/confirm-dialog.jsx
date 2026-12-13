import React, { useEffect, useState } from "react";
import { Button } from "./button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./dialog";

// Styled replacement for confirm()/alert() -- see issue #7. onConfirm may
// be async; a thrown error renders inline in the dialog (same pattern as
// the "Save config" dialog) instead of a second alert() popup, and the
// dialog stays open so the user can retry or cancel.
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel = "Delete",
  cancelLabel = "Cancel",
  destructive = true,
  confirmDisabled = false,
  hideCancel = false,
  onConfirm,
}) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (open) setError("");
  }, [open]);

  async function handleConfirm() {
    setPending(true);
    setError("");
    try {
      await onConfirm();
      onOpenChange(false);
    } catch (err) {
      setError(err.message);
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(v) => !pending && onOpenChange(v)}>
      <DialogContent>
        <DialogHeader title={title} description={description} />
        {error && (
          <DialogBody>
            <p className="text-sm text-destructive">{error}</p>
          </DialogBody>
        )}
        <DialogFooter>
          {!hideCancel && <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={pending}>
            {cancelLabel}
          </Button>}
          <Button
            type="button"
            variant={destructive ? "danger" : "default"}
            onClick={handleConfirm}
            disabled={pending || confirmDisabled}
          >
            {pending ? "Working…" : confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
