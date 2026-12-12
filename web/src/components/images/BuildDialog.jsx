import React, { useEffect, useState } from "react";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "../ui/dialog";
import { Input } from "../ui/input";
import { Button } from "../ui/button";
import { Field } from "../ui/label";
import { buildReference, defaultBuildTag } from "./buildLogic.js";

const VALID_TAG = /^[\w][\w.-]{0,127}$/;

export function BuildDialog({ recipe, target, onClose, onStart, onBuildConflict, onNoTarget }) {
  const [tag, setTag] = useState(() => defaultBuildTag(recipe.name));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [noTarget, setNoTarget] = useState(false);
  const reference = buildReference(target.registry, recipe.repository, tag);

  useEffect(() => setTag(defaultBuildTag(recipe.name)), [recipe.name]);

  async function start() {
    if (!VALID_TAG.test(tag)) {
      setError("Tag must be a valid Docker tag (1–128 characters).");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const build = await onStart(recipe, tag);
      onClose();
      return build;
    } catch (err) {
      if (err.status === 409) {
        onBuildConflict(err);
      } else if (err.status === 400 && /build target|not configured/i.test(err.message)) {
        setNoTarget(true);
        setError("No build target is configured.");
      } else {
        setError(err.message);
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader title={`Build ${recipe.name}`} description="Start a build using the saved recipe." />
        <DialogBody className="space-y-4 py-3">
          <Field label="Tag">
            <Input value={tag} onChange={(event) => setTag(event.target.value)} autoFocus />
          </Field>
          <div>
            <p className="mb-1 text-xs text-muted-foreground">Target reference</p>
            <code className="block break-all rounded bg-muted/40 p-2 text-xs">{reference}</code>
          </div>
          <p className="text-sm text-muted-foreground">Architecture: {target.architecture || "unknown"}</p>
          <p className="text-xs text-muted-foreground">
            Builds need internet access to download base images and packages.
          </p>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          {noTarget && <button type="button" className="text-sm text-accent underline" onClick={() => { onClose(); onNoTarget(); }}>Configure build target</button>}
        </DialogBody>
        <DialogFooter>
          <Button variant="secondary" onClick={onClose} disabled={busy}>Cancel</Button>
          <Button onClick={start} disabled={busy || !target.registry}>{busy ? "Starting…" : "Start build"}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
