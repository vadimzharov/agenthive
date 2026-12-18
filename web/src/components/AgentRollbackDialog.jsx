import React, { useEffect, useMemo, useRef, useState } from "react";
import { Loader2, RefreshCw } from "lucide-react";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "./ui/dialog";
import { Input } from "./ui/input";
import { api } from "../lib/api.js";
import { formatBackupBytes, previewAgentRollback, uploadAgentRollback, rollbackDefaults } from "../lib/agentBackup.js";
import { BackupFileDrop } from "./BackupFileDrop.jsx";

const MiB = 1024 * 1024;

export function AgentRollbackDialog({ instance, mode, open, onOpenChange, onDone }) {
  const [file, setFile] = useState(null);
  const [passphrase, setPassphrase] = useState("");
  const [plan, setPlan] = useState(null);
  const [planChecksum, setPlanChecksum] = useState("");
  const [planSignature, setPlanSignature] = useState("");
  const [previewing, setPreviewing] = useState(false);
  const [credentials, setCredentials] = useState([]);
  const [choices, setChoices] = useState({});
  const [restoreSettings, setRestoreSettings] = useState(rollbackDefaults(mode).restoreSettings);
  const [confirmed, setConfirmed] = useState(false);
  const [progress, setProgress] = useState(0);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [previewVersion, setPreviewVersion] = useState(0);
  const [busy, setBusy] = useState(false);
  const previewRequest = useRef(0);

  useEffect(() => {
    if (!open) {
      setFile(null); setPassphrase(""); setPlan(null); setPlanChecksum("");
      setPlanSignature(""); setChoices({}); setConfirmed(false); setProgress(0);
      setError(""); setNotice(""); setBusy(false); setPreviewVersion(0);
      setRestoreSettings(rollbackDefaults(mode).restoreSettings);
      return;
    }
    api.listCredentials({ attachable: true }).then(setCredentials).catch(() => setCredentials([]));
  }, [open, mode]);

  const previewOptions = useMemo(
    () => ({ passphrase, credentials: choices, restoreSettings }),
    [passphrase, choices, restoreSettings],
  );

  useEffect(() => {
    if (!open || !file || !passphrase) { setPreviewing(false); return undefined; }
    setPreviewing(true);
    const request = ++previewRequest.current;
    const sig = JSON.stringify([passphrase, choices, restoreSettings, previewVersion]);
    const timer = setTimeout(async () => {
      setError("");
      try {
        const result = await previewAgentRollback(instance.spec.id, file.slice(0, MiB, file.type), previewOptions);
        if (request !== previewRequest.current) return;
        setPlan(result);
        setPlanChecksum(result.checksum || "");
        setPlanSignature(sig);
      } catch (err) {
        if (request === previewRequest.current) setError(err.message);
      } finally {
        if (request === previewRequest.current) setPreviewing(false);
      }
    }, 500);
    return () => { clearTimeout(timer); previewRequest.current += 1; };
  }, [open, file, passphrase, choices, restoreSettings, instance.spec.id, previewOptions, previewVersion]);

  const currentSignature = JSON.stringify([passphrase, choices, restoreSettings, previewVersion]);
  const rp = plan?.restorePlan;
  const unresolved = rp?.unresolved;
  const resolved = !!plan && planSignature === currentSignature && !previewing && !unresolved;

  function chooseFile(selected) {
    setFile(selected); setPlan(null); setPlanSignature(""); setChoices({}); setError(""); setConfirmed(false); setNotice("");
  }

  const isFill = mode === "fill";
  const deployFromFile = plan?.deployFromFile ?? false;

  async function handleRestore(event) {
    event.preventDefault();
    if (!file || !resolved) return;
    if (!confirmed) { setConfirmed(true); return; }
    setBusy(true); setProgress(0); setError("");
    try {
      const result = await uploadAgentRollback(
        instance.spec.id, file,
        { ...previewOptions, planChecksum },
        (fraction) => setProgress(fraction),
      );
      onDone?.(result);
    } catch (err) {
      if (err.status === 409) {
        setNotice("The agent changed since the preview. Reading it again.");
        setPreviewVersion((v) => v + 1); setConfirmed(false);
      } else {
        setError(err.status === 400 && /entry/i.test(err.message) ? `${err.message} The new volumes were deleted.` : err.message);
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(v) => !busy && onOpenChange(v)}>
      <DialogContent size="xl">
        <DialogHeader
          title={isFill ? `Fill ${instance.spec.name} from a backup` : `Restore ${instance.spec.name} from a backup`}
          description={
            isFill
              ? "The agent is deployed with volumes from the backup file, with a new AgentHive key and passwords."
              : "Replaces this agent's volumes, and optionally its settings, with the ones in a backup file."
          }
        />
        <form onSubmit={handleRestore}>
          <DialogBody className="space-y-4">
            {progress > 0 && progress < 1 && <progress className="w-full" max="1" value={progress} aria-label="Upload progress" />}
            {progress >= 1 && <p className="text-sm text-muted-foreground">Uploaded. The restore is in progress; this can take a few minutes.</p>}
            {notice && <p className="text-sm text-muted-foreground">{notice}</p>}
            {error && <ErrorSection error={error} />}
            {confirmed ? (
              <ConfirmSection plan={rp} settingsChanges={plan.settingsChanges} restoreSettings={restoreSettings} deployFromFile={deployFromFile} isFill={isFill} />
            ) : (
              <>
                <BackupFileDrop file={file} onFile={chooseFile} />
                <label className="block text-sm font-medium">
                  Passphrase
                  <Input className="mt-1" type="password" autoComplete="off" value={passphrase} onChange={(event) => setPassphrase(event.target.value)} />
                </label>
                {previewing && <span className="text-sm text-muted-foreground">Reading backup preview…</span>}
                {rp && <PreviewSection
                  plan={rp} credentials={credentials} choices={choices}
                  onChoice={setChoices} previewing={previewing}
                  planSignature={planSignature} currentSignature={currentSignature}
                  settingsChanges={plan.settingsChanges}
                  restoreSettings={restoreSettings} onRestoreSettings={setRestoreSettings}
                  isFill={isFill} deployFromFile={deployFromFile}
                />}
              </>
            )}
          </DialogBody>
          <DialogFooter>
            <span className="mr-auto text-xs text-muted-foreground">
              {file && progress === 0 ? `Uploads ${formatBackupBytes(file.size)}. Keep this tab open until it's done.` : ""}
              {progress > 0 && "Keep this tab open."}
            </span>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={busy}>Cancel</Button>
            {progress > 0 ? null : (
              <Button type="submit" disabled={busy || !resolved}>
                {busy ? <><Loader2 className="h-3.5 w-3.5 animate-spin" /> Working…</> : confirmed ? <><RefreshCw className="h-3.5 w-3.5" /> {isFill ? "Deploy from backup" : "Restore"}</> : <>{isFill ? "Fill the volumes" : "Continue"}</>}
              </Button>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function PreviewSection({ plan, credentials, choices, onChoice, previewing, planSignature, currentSignature, settingsChanges, restoreSettings, onRestoreSettings, isFill, deployFromFile }) {
  return (
    <section aria-busy={previewing} className={`space-y-3 rounded-md border border-border p-3 text-sm transition-opacity ${previewing || planSignature !== currentSignature ? "opacity-50" : "opacity-100"}`}>
      {plan.agent && <p><b>{plan.agent.name || plan.name}</b> · {plan.agent.agentType || "Agent"} · {plan.agent.mode || "persistent"}</p>}
      {plan.volumes?.length > 0 && (
        <ul className="space-y-1">
          {plan.volumes.map((volume) => (
            <li key={volume.role}>{volume.role}: {formatBackupBytes(volume.usedBytes)} · {volume.restoreSize}{volume.raised ? " (size increased)" : ""}</li>
          ))}
        </ul>
      )}
      {settingsChanges?.length > 0 && (
        <>
          <div className="flex items-center gap-2 text-sm">
            <Checkbox checked={restoreSettings} onCheckedChange={(v) => onRestoreSettings(!!v)} />
            <span><b>Also restore the agent's settings</b><span className="block text-xs text-muted-foreground">{settingsChanges.length} setting{settingsChanges.length > 1 ? "s" : ""} differ from the backup.</span></span>
          </div>
          {restoreSettings && (
            <table className="w-full text-xs">
              <thead><tr className="text-muted-foreground font-mono text-[10px] uppercase"><th className="text-left p-1">Setting</th><th className="text-left p-1">Now</th><th className="text-left p-1">From backup</th></tr></thead>
              <tbody>
                {settingsChanges.map((sc) => (
                  <tr key={sc.field} className="border-t border-border"><td className="p-1 font-semibold">{sc.field}</td><td className="p-1">{sc.current}</td><td className="p-1">{sc.backup}</td></tr>
                ))}
              </tbody>
            </table>
          )}
        </>
      )}
      {plan.credentials?.map((credential) => (
        <div key={credential.id} className="block">
          {credential.name || credential.kind}
          {credential.available
            ? <span className="ml-2 text-muted-foreground">Attached</span>
            : <select aria-label={`Replacement for ${credential.name || credential.kind}`} className="ml-2 rounded border border-border bg-background p-1 text-sm" value={choices[credential.id] ?? ""} onChange={(event) => onChoice((current) => ({ ...current, [credential.id]: event.target.value }))}>
              <option value="">Leave out</option>
              {credentials.filter((item) => item.kind === credential.kind).map((item) => (
                <option key={item.id} value={item.id}>{item.name}</option>
              ))}
            </select>
          }
        </div>
      ))}
      {plan.leftOutCapabilities?.length > 0 && <p>Capabilities left out: {plan.leftOutCapabilities.join(", ")}</p>}
      {plan.warnings?.map((warning) => <p key={warning} className="text-amber-300">{warning}</p>)}
      <p className="text-sm text-muted-foreground">
        {deployFromFile
          ? "The agent is deployed with volumes from the file. Its old volumes are not touched."
          : "The agent restarts once. Its current volumes are deleted only after it runs again."}
      </p>
    </section>
  );
}

function ConfirmSection({ plan, settingsChanges, restoreSettings, deployFromFile, isFill }) {
  return (
    <div className="space-y-3">
      <p className="text-sm"><b>What changes:</b></p>
      <ul className="text-sm space-y-1 list-disc pl-4">
        {plan.volumes?.map((v) => <li key={v.role}>{v.role} volume: {formatBackupBytes(v.usedBytes)} → {v.restoreSize}</li>)}
      </ul>
      {restoreSettings && settingsChanges?.length > 0 && <p className="text-sm text-muted-foreground">Settings from the backup are applied.</p>}
      <p className="text-sm text-muted-foreground">
        {deployFromFile
          ? "The agent is deployed with volumes from the file."
          : "The agent restarts once. Its current volumes are deleted only after it runs again."}
      </p>
    </div>
  );
}

function ErrorSection({ error }) {
  return (
    <p role="alert" className="text-sm text-destructive">
      {error}
      {/upload|ingress|connection/i.test(error) && (
        <> <a className="underline" href="/docs/admin/install/#file-uploads" target="_blank" rel="noreferrer">Check the install guide's ingress upload settings.</a></>
      )}
    </p>
  );
}
