import React, { useEffect, useState } from "react";
import { ArrowLeft, Save, Trash2, TriangleAlert, Loader2 } from "lucide-react";
import { Button } from "./ui/button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { Input } from "./ui/input";
import { Field } from "./ui/label";
import { ExecTerminal } from "./ExecTerminal";
import { COPY_HINT } from "../lib/terminalClipboard";
import { api } from "../lib/api";

// "Access files" on a saved config (issue #25): a terminal into a short-
// lived helper pod holding the saved config's extracted files (internal/
// instances/configeditor.go). Nothing changes until Save; Discard (or
// walking away -- the backend reaps a session nobody's attached to after
// a few minutes) leaves the saved config exactly as it was. Reopening
// before then reattaches to the same session, unsaved edits included.
//
// setLeaveGuard registers a confirm-before-leaving check with App.jsx for
// in-app navigation (the sidebar); beforeunload covers closing/reloading
// the browser tab itself.
export function ConfigFilesPage({ name, onBack, setLeaveGuard }) {
  const [session, setSession] = useState(null);
  const [startError, setStartError] = useState("");
  const [status, setStatus] = useState("connecting");
  const [saving, setSaving] = useState(false);
  const [actionError, setActionError] = useState("");
  const [saveAsOpen, setSaveAsOpen] = useState(false);
  const [saveAsName, setSaveAsName] = useState("");
  const [saveAsError, setSaveAsError] = useState("");
  const [discardOpen, setDiscardOpen] = useState(false);

  useEffect(() => {
    let cancelled = false;
    setSession(null);
    setStartError("");
    api
      .startConfigEditSession(name)
      .then((s) => !cancelled && setSession(s))
      .catch((err) => !cancelled && setStartError(err.message));
    return () => {
      cancelled = true;
    };
  }, [name]);

  // Only while a session is actually open -- a failed start has nothing
  // to lose by leaving.
  useEffect(() => {
    if (!session) return;
    const message = `"Access files" on ${name} is still open. Unsaved changes are kept for a few minutes in case you come back, then discarded.`;
    setLeaveGuard(() => () => window.confirm(`${message}\n\nLeave this page?`));
    const onBeforeUnload = (e) => {
      e.preventDefault();
      e.returnValue = message;
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => {
      setLeaveGuard(null);
      window.removeEventListener("beforeunload", onBeforeUnload);
    };
  }, [session, name, setLeaveGuard]);

  // Ends the session from this page: drop the guard first so leaving
  // afterwards doesn't ask about a session that no longer exists.
  function finish() {
    setSession(null);
    setLeaveGuard(null);
    onBack({ force: true });
  }

  async function handleSave() {
    setActionError("");
    setSaving(true);
    try {
      await api.saveConfigEditSession(name);
      finish();
    } catch (err) {
      setActionError(err.message);
    } finally {
      setSaving(false);
    }
  }

  async function handleSaveAs(e) {
    e.preventDefault();
    setSaveAsError("");
    setSaving(true);
    try {
      await api.saveConfigEditSession(name, saveAsName);
      setSaveAsOpen(false);
      finish();
    } catch (err) {
      setSaveAsError(err.message);
    } finally {
      setSaving(false);
    }
  }

  async function confirmDiscard() {
    await api.discardConfigEditSession(name);
    finish();
  }

  return (
    <div className="flex h-screen flex-col">
      <div className="flex items-center justify-between gap-4 border-b border-border px-6 py-3 shrink-0">
        <div className="flex items-center gap-3 min-w-0">
          <Button variant="ghost" size="sm" onClick={() => onBack()}>
            <ArrowLeft className="h-3.5 w-3.5" /> Saved configs
          </Button>
          <span className="font-medium text-sm truncate">{name}</span>
          {session && <span className="text-xs text-muted-foreground">{session.agentType}</span>}
        </div>
        <div className="flex items-center gap-2">
          {actionError && <span className="text-xs text-destructive max-w-md truncate" title={actionError}>{actionError}</span>}
          <Button size="sm" onClick={handleSave} disabled={!session || saving}>
            <Save className="h-3.5 w-3.5" /> {saving ? "Saving…" : "Save changes"}
          </Button>
          <Button
            size="sm"
            variant="secondary"
            disabled={!session || saving}
            onClick={() => {
              setSaveAsName(`${name}-edited`.slice(0, 63));
              setSaveAsError("");
              setSaveAsOpen(true);
            }}
          >
            Save as…
          </Button>
          <Button size="sm" variant="danger" disabled={!session || saving} onClick={() => setDiscardOpen(true)}>
            <Trash2 className="h-3.5 w-3.5" /> Discard
          </Button>
        </div>
      </div>

      <div className="flex items-start gap-2 bg-amber-500/10 px-6 py-1.5 text-xs text-amber-400 shrink-0">
        <TriangleAlert className="h-3.5 w-3.5 shrink-0 mt-px" />
        <span>
          These files include login tokens (e.g. <code>.credentials.json</code>, <code>auth.json</code>) -- anyone
          with this terminal can read them. <code>skills/</code> and opencode's fleet <code>opencode.json</code> are
          fleet-managed and replaced on restore, so edits to them here have no effect. Codex's <code>config.toml</code>
          is user-owned and is restored.
        </span>
      </div>

      {session && (
        <div className="shrink-0 border-b border-border px-6 py-1 text-xs text-muted-foreground">{COPY_HINT}</div>
      )}
      <div className="flex-1 overflow-hidden bg-black">
        {startError ? (
          <div className="max-w-xl mx-auto px-8 py-8">
            <p className="text-sm text-destructive">Couldn't open this saved config's files: {startError}</p>
          </div>
        ) : !session ? (
          <div className="max-w-xl mx-auto px-8 py-8">
            <p className="flex items-center gap-2 text-sm text-muted-foreground">
              <Loader2 className="h-4 w-4 animate-spin" /> Starting a session and extracting files…
            </p>
          </div>
        ) : (
          <ExecTerminal
            wsPath={`/api/saved-configs/${encodeURIComponent(name)}/edit-session/shell`}
            onStatus={setStatus}
          />
        )}
      </div>
      {session && (
        <div className="flex justify-between shrink-0 border-t border-border px-6 py-1 text-xs text-muted-foreground">
          <span>Session ends {new Date(session.expiresAt).toLocaleTimeString()} at the latest -- save before then.</span>
          <span>{status === "open" ? "Connected" : status === "connecting" ? "Connecting…" : "Disconnected"}</span>
        </div>
      )}

      <Dialog open={saveAsOpen} onOpenChange={(v) => !saving && setSaveAsOpen(v)}>
        <DialogContent>
          <DialogHeader title="Save as a new saved config" />
          <form onSubmit={handleSaveAs}>
            <DialogBody>
              <p className="text-xs text-muted-foreground mb-2">
                Saves these files under a new name and ends this session. "{name}" itself stays unchanged.
              </p>
              <Field label="New saved config name">
                <Input
                  required
                  pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
                  maxLength={63}
                  value={saveAsName}
                  onChange={(e) => setSaveAsName(e.target.value)}
                />
              </Field>
              {saveAsError && <p className="text-sm text-destructive mb-2">{saveAsError}</p>}
            </DialogBody>
            <DialogFooter>
              <Button type="button" variant="secondary" onClick={() => setSaveAsOpen(false)} disabled={saving}>
                Cancel
              </Button>
              <Button type="submit" disabled={saving}>
                {saving ? "Saving…" : "Save"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={discardOpen}
        onOpenChange={setDiscardOpen}
        title={`Discard changes to "${name}"?`}
        description="Ends this session. The saved config stays exactly as it was before you opened it."
        confirmLabel="Discard"
        onConfirm={confirmDiscard}
      />
    </div>
  );
}
