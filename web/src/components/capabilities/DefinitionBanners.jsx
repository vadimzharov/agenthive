import React, { useState } from "react";
import { AlertTriangle, AlertCircle, Info, RotateCcw, Eye } from "lucide-react";
import { Card } from "../ui/card";
import { Button } from "../ui/button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { ConfirmDialog } from "../ui/confirm-dialog";
import { DiffView } from "./DiffView";
import { specToYaml } from "./yamlSpec.js";

function Banner({ icon: Icon, className, title, children, actions }) {
  return (
    <Card role="status" className={`flex items-start gap-3 p-4 text-sm ${className}`}>
      <Icon className="mt-0.5 h-4 w-4 shrink-0" />
      <div className="min-w-0 flex-1">
        <p className="font-semibold">{title}</p>
        {children}
      </div>
      {actions && <div className="flex shrink-0 flex-col gap-1.5 sm:flex-row">{actions}</div>}
    </Card>
  );
}

export function DefinitionBanners({ status, spec, builtIn, onReset, onOpenTab }) {
  const [diffOpen, setDiffOpen] = useState(false);
  const [resetConfirm, setResetConfirm] = useState(false);
  const [resetError, setResetError] = useState("");

  const isNewer = status.newerBuiltInAvailable;
  const isModified = status.modified && !isNewer;
  const isValid = status.valid;
  const hasDiffData = !!(spec && builtIn);

  const diffResetActions = (
    <>
      <Button type="button" size="sm" variant="ghost" onClick={() => setDiffOpen(true)}>
        <Eye className="mr-1 h-3 w-3" />View diff
      </Button>
      <Button type="button" size="sm" variant="secondary" onClick={() => { setResetError(""); setResetConfirm(true); }}>
        <RotateCcw className="mr-1 h-3 w-3" />Reset to built-in
      </Button>
    </>
  );

  const handleReset = async () => {
    try {
      await onReset();
      setResetConfirm(false);
    } catch (err) {
      setResetError(err.message);
    }
  };

  return (
    <>
      <div className="space-y-2">
        {isNewer && (
          <Banner icon={AlertTriangle} className="border-amber-500/40 bg-amber-500/10 text-amber-800 dark:text-amber-200" title="Newer built-in available" actions={hasDiffData ? diffResetActions : null}>
            <p className="mt-1 text-xs">This definition was edited here, so it was kept as you left it. Unchanged built-ins update on their own.</p>
          </Banner>
        )}
        {isModified && (
          <Banner icon={Info} className="border-border bg-muted/40" title="Edited" actions={hasDiffData ? diffResetActions : null}>
            <p className="mt-1 text-xs text-muted-foreground">This definition has been edited from the built-in.</p>
          </Banner>
        )}
        {!isValid && (
          <Banner icon={AlertCircle} className="border-destructive/40 bg-destructive/10 text-destructive"
            actions={onOpenTab ? (
              <Button type="button" size="sm" variant="secondary" onClick={onOpenTab}>Open definition</Button>
            ) : null}>
            <p className="mt-1 text-xs">{status.message || "Definition validation failed."}</p>
          </Banner>
        )}
      </div>

      {hasDiffData && (
        <Dialog open={diffOpen} onOpenChange={setDiffOpen}>
          <DialogContent size="xl">
            <DialogHeader title="Built-in vs. your version" description="Lines marked red are yours and would be lost on reset; green comes from the new built-in." />
            <DialogBody>
              <DiffView oldText={specToYaml(builtIn)} newText={specToYaml(spec)} />
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setDiffOpen(false)}>Close</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}

      <ConfirmDialog
        open={resetConfirm}
        onOpenChange={(open) => { if (!open) { setResetConfirm(false); setResetError(""); } }}
        title="Reset to built-in"
        description="This replaces the whole definition with the built-in version. Your changes will be discarded. Agents using this capability will be marked Update available."
        confirmLabel="Reset to built-in"
        destructive
        onConfirm={handleReset}
      />
      {resetError && (
        <p role="alert" className="text-sm text-destructive">Reset failed: {resetError}</p>
      )}
    </>
  );
}
