import React, { useState } from "react";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "../ui/dialog";
import { Input, Textarea } from "../ui/input";
import { Field } from "../ui/label";
import { Button } from "../ui/button";
import { catalogPrefill } from "./buildLogic.js";
import { PullCredentialSelect } from "../PullCredentialSelect";

export function AddToolboxDialog({ build, images, onClose, onSave }) {
  const [entry, setEntry] = useState(() => catalogPrefill(build, undefined, false, images));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function save(event) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await onSave({ ...entry, name: entry.name.trim(), repository: entry.repository.trim(), tag: entry.tag.trim() });
      onClose();
    } catch (err) { setError(err.message); }
    finally { setBusy(false); }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader title="Add toolbox image" description="This adds a catalog entry for future agents. It does not change the default or existing agents." />
        <form onSubmit={save}>
          <DialogBody>
            <Field label="Name"><Input required value={entry.name} onChange={(e) => setEntry({ ...entry, name: e.target.value })} /></Field>
            <Field label="Repository"><Input required value={entry.repository} onChange={(e) => setEntry({ ...entry, repository: e.target.value })} /></Field>
            <Field label="Tag"><Input required value={entry.tag} onChange={(e) => setEntry({ ...entry, tag: e.target.value })} /></Field>
            <Field label="Description"><Textarea rows={2} value={entry.description} onChange={(e) => setEntry({ ...entry, description: e.target.value })} /></Field>
            <PullCredentialSelect
              value={entry.pullCredential || ""}
              onChange={(pullCredential) => setEntry((current) => ({ ...current, pullCredential }))}
            />
            {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={busy}>{busy ? "Saving…" : "Add to toolbox images"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
