import React, { useCallback, useEffect, useRef, useState } from "react";
import { AlertTriangle, ArrowDownToLine, ArrowLeft, ArrowUpToLine, Check, Copy, Dice5, Download, FileText, Info, Loader2, Lock, RefreshCw, X } from "lucide-react";
import { SettingsTile } from "./ui/settings-tile";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { Button } from "./ui/button";
import { Input } from "./ui/input";
import { Checkbox } from "./ui/checkbox";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "./ui/select";
import { api } from "../lib/api";
import { DOCS } from "../lib/docsLinks";
import { generatePassphrase } from "../lib/backupPassphrase";
import { PendingUpload } from "./PendingUpload";
import { RestoreReport } from "./RestoreReport";

// ------------------------------------------------------------------ tile

export function BackupRestoreTile({ isAdmin }) {
  if (!isAdmin) return null;
  return <BackupRestoreAdminTile />;
}

function BackupRestoreAdminTile() {
  const [options, setOptions] = useState(null);
  const [restoreStatus, setRestoreStatus] = useState(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [backupDone, setBackupDone] = useState(null);
  const [backupDialogOpen, setBackupDialogOpen] = useState(false);
  const [restoreDialogOpen, setRestoreDialogOpen] = useState(false);
  const [restoreReport, setRestoreReport] = useState(null);

  useEffect(() => {
    Promise.all([
      api.getBackupOptions().catch((e) => { setError(e.message); return null; }),
      api.getRestoreStatusCurrent().catch((e) => { setError(e.message); return null; }),
    ]).then(([opts, rs]) => {
      setOptions(opts);
      setRestoreStatus(rs);
      if (rs?.restore?.phase === "done") {
        setRestoreReport(rs.restore);
      }
    }).finally(() => setLoading(false));
  }, []);

  // After a backup download, show the summary.
  const handleBackupDone = useCallback((info) => {
    setBackupDone(info);
  }, []);

  // After a restore finishes, reload.
  const handleRestoreDone = useCallback(() => {
    setRestoreDialogOpen(false);
    api.getRestoreStatusCurrent().then((rs) => {
      setRestoreStatus(rs);
      if (rs?.restore?.phase === "done") {
        setRestoreReport(rs.restore);
      }
    });
  }, []);

  // Reload tile after discarding a pending upload.
  const handleDiscardUpload = useCallback(() => {
    api.deleteRestoreCurrent().then(() => {
      api.getRestoreStatusCurrent().then((rs) => setRestoreStatus(rs));
    });
  }, []);

  const installEmpty = restoreStatus?.installEmpty ?? false;
  const found = restoreStatus?.found ?? [];
  const pendingUpload = restoreStatus?.upload;

  return (
    <>
      <SettingsTile title="Backup and restore" description={<>One encrypted file with AgentHive's configuration: settings, users, credentials, definitions, templates, webhooks and the list of agents. Agents' volumes aren't in it: back those up per agent. <a href={DOCS.settingsPage + "#backup-and-restore"} target="_blank" rel="noopener" className="text-accent hover:underline text-xs">Learn more</a></>}>
        {loading ? <p className="text-sm text-muted-foreground">Loading…</p> : error ? <p className="text-sm text-destructive">{error}</p> :
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            {/* Backup half */}
            <div className="rounded-lg border border-border p-4">
              <h4 className="flex items-center gap-2 text-sm font-semibold mb-1.5">
                <ArrowDownToLine className="h-3.5 w-3.5" /> Back up
              </h4>
              <p className="text-xs text-muted-foreground mb-3">Download the configuration of this install. Do it before an upgrade, and keep the file and its passphrase outside the cluster.</p>
              <Button size="sm" onClick={() => setBackupDialogOpen(true)}>
                <Download className="h-3.5 w-3.5" /> Back up…
              </Button>
            </div>
            {/* Restore half */}
            <div className="rounded-lg border border-border p-4">
              <h4 className="flex items-center gap-2 text-sm font-semibold mb-1.5">
                <ArrowUpToLine className="h-3.5 w-3.5" /> Restore
              </h4>
              {installEmpty ? (
                <>
                  <p className="text-xs text-muted-foreground mb-3">This install is empty, so a backup can be restored into it. Agents whose namespaces still exist are connected again without a restart.</p>
                  <Button size="sm" onClick={() => setRestoreDialogOpen(true)}>
                    <ArrowUpToLine className="h-3.5 w-3.5" /> Restore from a backup…
                  </Button>
                </>
              ) : (
                <>
                  <p className="text-xs text-muted-foreground mb-2">Only into a new, empty install. This one already has:</p>
                  <ul className="text-xs text-muted-foreground mb-3 space-y-0.5 list-disc pl-4">
                    {found.slice(0, 8).map((f, i) => <li key={i}>{f}</li>)}
                    {found.length > 8 && <li>…and {found.length - 8} more</li>}
                  </ul>
                  <Button size="sm" disabled>
                    <ArrowUpToLine className="h-3.5 w-3.5" /> Restore from a backup…
                  </Button>
                  <p className="text-xs text-muted-foreground mt-2">To recover from a lost cluster or control plane, install AgentHive again and restore there. <a href={DOCS.settingsPage + "#recovery"} target="_blank" rel="noopener" className="text-accent hover:underline">Recovery guide</a></p>
                </>
              )}
            </div>
          </div>
        }
        {/* Pending upload */}
        {pendingUpload && !restoreReport && (
          <PendingUpload upload={pendingUpload} onDiscard={handleDiscardUpload} onContinue={() => setRestoreDialogOpen(true)} />
        )}
        {/* Backup done summary */}
        {backupDone && (
          <div className="mt-4 space-y-2">
            <div className="flex items-start gap-2 rounded-md border border-sky-500/30 bg-sky-500/6 p-3 text-xs text-sky-200">
              <Check className="h-3.5 w-3.5 mt-0.5 flex-none" />
              <div className="flex-1">
                <span className="font-semibold">Backup downloaded:</span>{" "}
                <code className="text-[11px]">{backupDone.filename}</code> · {backupDone.size} · {backupDone.summary}
                {backupDone.secretValues && " · Secret values included."}
              </div>
            </div>
            {backupDone.warnings?.length > 0 && (
              <div className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/8 p-3 text-xs text-amber-200">
                <AlertTriangle className="h-3.5 w-3.5 mt-0.5 flex-none" />
                <div>
                  <span className="font-semibold">{backupDone.warnings.length} warning{backupDone.warnings.length > 1 ? "s" : ""}.</span>
                  <ul className="mt-1 space-y-0.5 list-disc pl-4">{backupDone.warnings.map((w, i) => <li key={i}>{w}</li>)}</ul>
                </div>
              </div>
            )}
          </div>
        )}
        {/* Restore report */}
        {restoreReport && <RestoreReport report={restoreReport} onDismiss={() => { api.deleteRestoreCurrent().then(() => setRestoreReport(null)); }} />}
      </SettingsTile>
      <BackupDialog open={backupDialogOpen} onOpenChange={setBackupDialogOpen} options={options} onDone={handleBackupDone} />
      <RestoreDialog open={restoreDialogOpen} onOpenChange={setRestoreDialogOpen} onDone={handleRestoreDone} pendingUpload={pendingUpload} />
    </>
  );
}

// ------------------------------------------------------------------ backup dialog

function BackupDialog({ open, onOpenChange, options, onDone }) {
  const [passphrase, setPassphrase] = useState("");
  const [includeSecrets, setIncludeSecrets] = useState(true);
  const [includeSaved, setIncludeSaved] = useState(false);
  const [savedPassphrase, setSavedPassphrase] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (open) {
      setError("");
      setPassphrase("");
      setSavedPassphrase(false);
      setPending(false);
      if (options) {
        setIncludeSecrets(options.secretValues);
      }
    }
  }, [open, options]);

  const secretsDisabled = options?.secretValues === false;

  function handleGeneratePassphrase() {
    setPassphrase(generatePassphrase());
    setSavedPassphrase(false);
  }

  async function handleBackup() {
    if (passphrase.length < 16) {
      setError("Passphrase must be at least 16 characters.");
      return;
    }
    if (!savedPassphrase) {
      setError("Confirm you've saved the passphrase.");
      return;
    }
    setPending(true);
    setError("");
    try {
      const resp = await api.createControlPlaneBackup({
        passphrase,
        includeSecretValues: includeSecrets && !secretsDisabled,
        includeSavedConfigs: includeSaved,
      });
      // Download through the browser's own download manager via a hidden link.
      const a = document.createElement("a");
      a.href = resp.downloadUrl;
      a.download = "";
      a.style.display = "none";
      document.body.appendChild(a);
      a.click();
      document.body.removeChild(a);
      onOpenChange(false);
      onDone?.({
        filename: resp.filename || "agenthive-backup.tar.gz.age",
        size: resp.size || "backup complete",
        summary: resp.summary || "backup complete",
        secretValues: includeSecrets && !secretsDisabled,
        warnings: resp.warnings || [],
      });
    } catch (err) {
      setError(err.message);
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(v) => !pending && onOpenChange(v)}>
      <DialogContent size="lg">
        <DialogHeader title="Back up AgentHive" description="Downloads one encrypted file. AgentHive keeps no copy." />
        <DialogBody>
          <div className="font-mono text-xs uppercase tracking-wider text-muted-foreground mb-3">What to include</div>
          <div className={`flex items-start gap-2 text-sm py-1 ${secretsDisabled ? "opacity-50" : ""}`}>
            <Checkbox
              checked={includeSecrets && !secretsDisabled}
              onCheckedChange={(v) => { if (!secretsDisabled) setIncludeSecrets(!!v); }}
              disabled={secretsDisabled}
            />
            <div>
              <span className="font-semibold">Include secret values</span>
              {!secretsDisabled && <p className="text-xs text-muted-foreground mt-0.5">Credential values, password hashes of local users, API keys and webhook secrets. Without them, restored credentials need their values entered again, and local users and API keys don't come back.</p>}
            </div>
          </div>
          {secretsDisabled && (
            <div className="flex items-start gap-2 rounded-md border p-3 text-xs text-muted-foreground ml-6 my-1">
              <Lock className="h-3.5 w-3.5 mt-0.5 flex-none" />
              <div>
                {options?.reason === "authModeNone"
                  ? "Not available without sign-in: everyone who opens AgentHive is an admin, so the file could be made by anyone who reaches it. A full backup needs the <code>agenthive backup</code> command and cluster access."
                  : "Turned off for this install by the chart value <code>backup.ui.secretValues: false</code>, so admins can't read other users' credentials through a backup. A full backup needs the <code>agenthive backup</code> command and cluster access."}
              </div>
            </div>
          )}
          <div className="flex items-start gap-2 text-sm py-1">
            <Checkbox checked={includeSaved} onCheckedChange={(v) => setIncludeSaved(!!v)} />
            <div>
              <span className="font-semibold">Include saved configs</span>
              <p className="text-xs text-muted-foreground mt-0.5">The files on the saved-configs volume. They can contain sign-ins and session history.</p>
            </div>
          </div>
          {!secretsDisabled && includeSecrets && (
            <div className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/8 p-3 text-xs text-amber-200 mt-3">
              <AlertTriangle className="h-3.5 w-3.5 mt-0.5 flex-none" />
              <div><span className="font-semibold">This file can hold every user's credential values.</span> Anyone with the file and its passphrase can read them, you included. Making it writes an audit line.</div>
            </div>
          )}
          <div className="mt-3">
            <label className="text-xs font-semibold block mb-1.5">Passphrase</label>
            <div className="flex gap-2">
              <Input value={passphrase} onChange={(e) => { setPassphrase(e.target.value); setSavedPassphrase(false); }} className="font-mono text-sm flex-1" placeholder="Generated or typed passphrase" />
              <Button variant="secondary" size="sm" onClick={() => navigator.clipboard?.writeText(passphrase)}>
                <Copy className="h-3.5 w-3.5" /> Copy
              </Button>
              <Button variant="secondary" size="sm" onClick={handleGeneratePassphrase}>
                <Dice5 className="h-3.5 w-3.5" /> Generate
              </Button>
            </div>
          </div>
          <div className="flex items-start gap-2 text-sm py-1">
            <Checkbox checked={savedPassphrase} onCheckedChange={(v) => setSavedPassphrase(!!v)} />
            <span>I've saved this passphrase somewhere safe</span>
          </div>
          <div className="flex items-start gap-2 rounded-md border p-3 text-xs text-muted-foreground mt-1">
            <Lock className="h-3.5 w-3.5 mt-0.5 flex-none" />
            <div>Without the passphrase the file can't be opened. AgentHive doesn't store it.</div>
          </div>
          {error && <p className="mt-2 text-sm text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="secondary" onClick={() => onOpenChange(false)} disabled={pending}>Cancel</Button>
          <Button onClick={handleBackup} disabled={pending || passphrase.length < 16 || !savedPassphrase}>
            {pending ? <><Loader2 className="h-3.5 w-3.5 animate-spin" /> Working…</> : <><Download className="h-3.5 w-3.5" /> Download backup</>}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// ------------------------------------------------------------------ restore dialog

const RESTORE_STEPS = ["Upload", "Preview", "Confirm", "Restore", "Report"];

function RestoreDialog({ open, onOpenChange, onDone, pendingUpload }) {
  const [step, setStep] = useState(0); // 0=upload, 1=preview, 2=confirm, 3=restore, 4=report
  const [file, setFile] = useState(null);
  const [passphrase, setPassphrase] = useState("");
  const [uploadId, setUploadId] = useState(null);
  const [preview, setPreview] = useState(null);
  const [planChecksum, setPlanChecksum] = useState("");
  const [leaveOutApiKeys, setLeaveOutApiKeys] = useState(false);
  const [scReplacements, setScReplacements] = useState({});
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [restoring, setRestoring] = useState(false);
  const [restoreState, setRestoreState] = useState(null);
  const pollRef = useRef(null);

  useEffect(() => {
    if (open) {
      setFile(null); setPassphrase(""); setPreview(null);
      setPlanChecksum(""); setError("");
      setLeaveOutApiKeys(false); setScReplacements({});
      setPending(false); setRestoring(false); setRestoreState(null);
      // If resuming from a pending upload, start at the preview step.
      if (pendingUpload) {
        setStep(1);
        setUploadId("current");
      } else {
        setStep(0);
        setUploadId(null);
      }
    }
  }, [open, pendingUpload]);

  // Poll restore status while restoring.
  useEffect(() => {
    if (!restoring) return;
    pollRef.current = setInterval(async () => {
      try {
        const rs = await api.getRestoreStatusCurrent();
        setRestoreState(rs);
        if (rs?.restore) {
          if (rs.restore.phase === "done") {
            clearInterval(pollRef.current);
            setRestoring(false);
            setStep(4);
            onDone?.();
          } else if (rs.restore.phase === "incomplete") {
            clearInterval(pollRef.current);
            setRestoring(false);
            setStep(4);
          }
        }
      } catch { /* keep polling */ }
    }, 3000);
    return () => clearInterval(pollRef.current);
  }, [restoring, onDone]);

  async function handleUpload() {
    if (!file || !passphrase) { setError("File and passphrase are required."); return; }
    setPending(true); setError("");
    try {
      const buf = await file.arrayBuffer();
      const uploadResp = await api.uploadRestore(new Uint8Array(buf));
      setUploadId(uploadResp.id);
      // Immediately read the preview.
      const previewResp = await api.previewRestore(uploadResp.id, {
        passphrase,
        leaveOutApiKeys: false,
        storageClassReplacements: {},
      });
      setPreview(previewResp.plan);
      setPlanChecksum(previewResp.planChecksum);
      setStep(1);
    } catch (err) {
      // If a restore upload already exists, switch to resume mode.
      if (err.message?.includes("already exists") || err.message?.includes("discard")) {
        setUploadId("current");
        setStep(1);
        setError("");
        setPending(false);
        return;
      }
      setError(err.message);
    } finally {
      setPending(false);
    }
  }

  // Resume from a pending upload: read the preview with the passphrase.
  async function handleResumePreview() {
    if (!passphrase) { setError("Passphrase is required."); return; }
    setPending(true); setError("");
    try {
      const previewResp = await api.previewRestore("current", {
        passphrase,
        leaveOutApiKeys: false,
        storageClassReplacements: {},
      });
      setPreview(previewResp.plan);
      setPlanChecksum(previewResp.planChecksum);
    } catch (err) {
      setError(err.message);
    } finally {
      setPending(false);
    }
  }

  async function handlePreviewRefresh() {
    if (!uploadId || !passphrase) return;
    setPending(true); setError("");
    try {
      const previewResp = await api.previewRestore(uploadId, {
        passphrase,
        leaveOutApiKeys,
        storageClassReplacements: scReplacements,
      });
      setPreview(previewResp.plan);
      setPlanChecksum(previewResp.planChecksum);
    } catch (err) {
      setError(err.message);
    } finally {
      setPending(false);
    }
  }

  async function handleApply() {
    setPending(true); setError("");
    try {
      await api.applyRestore(uploadId, {
        passphrase,
        planChecksum,
        leaveOutApiKeys,
        storageClassReplacements: scReplacements,
      });
      setPending(false);
      setRestoring(true);
      setStep(3);
      // Signal App.jsx to show the waiting screen when 401s start.
      sessionStorage.setItem("restoreWaiting", "1");
    } catch (err) {
      setError(err.message);
      setPending(false);
    }
  }

  function handleClose() {
    clearInterval(pollRef.current);
    setRestoring(false);
    onOpenChange(false);
  }

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent size="xl" className="max-w-3xl">
        <DialogHeader title="Restore from a backup" description={step < 2 ? "Nothing changes until you confirm." : step === 2 ? "Check what happens, then restore." : step === 3 ? "AgentHive will restart." : "Review the restore results."} />
        <DialogBody>
          <div className="flex gap-1.5 mb-4">
            {RESTORE_STEPS.map((s, i) => (
              <span key={s} className={`text-xs px-2.5 py-1 rounded-full border ${i < step ? "border-green-500/60 text-green-400" : i === step ? "border-accent text-accent font-semibold" : "border-border text-muted-foreground"}`}>
                {i < step ? "✓ " : ""}{s}
              </span>
            ))}
          </div>

          {step === 0 && <RestoreUploadStep file={file} setFile={setFile} passphrase={passphrase} setPassphrase={setPassphrase} onUpload={handleUpload} pending={pending} error={error} />}
          {step === 1 && !preview && pendingUpload && <RestoreResumeStep passphrase={passphrase} setPassphrase={setPassphrase} onResume={handleResumePreview} pending={pending} error={error} />}
          {step === 1 && preview && <RestorePreviewStep preview={preview} leaveOutApiKeys={leaveOutApiKeys} setLeaveOutApiKeys={setLeaveOutApiKeys} scReplacements={scReplacements} setScReplacements={setScReplacements} onRefresh={handlePreviewRefresh} pending={pending} error={error} />}
          {step === 2 && <RestoreConfirmStep preview={preview} leaveOutApiKeys={leaveOutApiKeys} scReplacements={scReplacements} />}
          {step === 3 && <RestoreRunningStep restoreState={restoreState} />}
          {step === 4 && <RestoreReportStep restoreState={restoreState} onDone={onDone} />}

          {error && <p className="mt-2 text-sm text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <span className="text-xs text-muted-foreground mr-auto">{step === 1 && "Nothing has changed yet."}{step === 2 && "Refused if anything changed since the preview."}</span>
          {step === 0 && <>
            <Button variant="secondary" onClick={handleClose}>Cancel</Button>
            <Button onClick={handleUpload} disabled={pending || !file || !passphrase}>Read backup</Button>
          </>}
          {step === 1 && !preview && pendingUpload && <>
            <Button variant="secondary" onClick={handleClose}>Cancel</Button>
            <Button onClick={handleResumePreview} disabled={pending || !passphrase}>Read backup</Button>
          </>}
          {step === 1 && preview && <>
            <Button variant="secondary" onClick={handleClose}>Cancel</Button>
            <Button onClick={() => setStep(2)} disabled={pending || preview?.unresolvedStorageClasses?.length > 0}>Continue</Button>
          </>}
          {step === 2 && <>
            <Button variant="secondary" onClick={() => setStep(1)} disabled={pending}><ArrowLeft className="h-3.5 w-3.5" /> Back</Button>
            <Button variant="danger" onClick={handleApply} disabled={pending}>{pending ? <><Loader2 className="h-3.5 w-3.5 animate-spin" /> Working…</> : <><RefreshCw className="h-3.5 w-3.5" /> Restore</>}</Button>
          </>}
          {step === 4 && <>
            <Button variant="secondary" onClick={() => { api.deleteRestoreCurrent().catch(() => {}); handleClose(); }}>Dismiss</Button>
          </>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function RestoreUploadStep({ file, setFile, passphrase, setPassphrase, onUpload, pending, error }) {
  function chooseFile() {
    const input = document.createElement("input");
    input.type = "file";
    input.accept = ".tar.gz.age,.age,.gz";
    input.onchange = () => setFile(input.files[0]);
    input.click();
  }

  function handleDrop(e) {
    e.preventDefault();
    e.stopPropagation();
    if (e.dataTransfer?.files?.[0]) {
      setFile(e.dataTransfer.files[0]);
    }
  }

  function handleDragOver(e) {
    e.preventDefault();
    e.stopPropagation();
  }

  return (
    <div>
      <div
        className={`rounded-lg border-2 p-5 text-sm mb-3 cursor-pointer ${file ? "border-accent/50 bg-accent/4 text-foreground flex items-center gap-3" : "border-dashed border-border text-muted-foreground"}`}
        onClick={chooseFile}
        onDrop={handleDrop}
        onDragOver={handleDragOver}
      >
        {file ? <>
          <FileText className="h-5 w-5 flex-none" />
          <div><div className="font-mono text-xs">{file.name}</div><div className="text-xs text-muted-foreground mt-0.5">{Math.round(file.size / 1024)} KiB · <span className="text-accent cursor-pointer">Choose another file</span></div></div>
        </> : <>
          <div className="text-center">Drop a backup file here or click to choose</div>
        </>}
      </div>
      <div className="mb-3">
        <label className="text-xs font-semibold block mb-1.5">Passphrase</label>
        <Input type="password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} placeholder="The backup's passphrase" />
      </div>
      <p className="text-xs text-muted-foreground">The file is kept, still encrypted, for 24 hours or until the restore ends. The passphrase isn't kept.</p>
    </div>
  );
}

// Resume step: shown when continuing from a pending upload.
// The file is already uploaded; the user needs to enter the passphrase.
function RestoreResumeStep({ passphrase, setPassphrase, onResume, pending, error }) {
  return (
    <div>
      <div className="flex items-start gap-2 rounded-md border border-accent/30 bg-accent/4 p-3 text-xs mb-3">
        <FileText className="h-3.5 w-3.5 mt-0.5 flex-none" />
        <div>
          <span className="font-semibold">Resuming from a pending upload.</span>
          Enter the passphrase to read the backup preview.
        </div>
      </div>
      <div className="mb-3">
        <label className="text-xs font-semibold block mb-1.5">Passphrase</label>
        <Input type="password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} placeholder="The backup's passphrase" />
      </div>
      <p className="text-xs text-muted-foreground">The file is kept, still encrypted, for 24 hours or until the restore ends. The passphrase isn't kept.</p>
    </div>
  );
}

function RestorePreviewStep({ preview, leaveOutApiKeys, setLeaveOutApiKeys, scReplacements, setScReplacements, onRefresh, pending, error }) {
  if (!preview) return <p className="text-sm text-muted-foreground">Loading preview…</p>;
  const counts = preview.counts || {};
  return (
    <div className="space-y-4">
      {/* Counts */}
      <div className="grid grid-cols-3 gap-2 sm:grid-cols-6">
        {Object.entries(counts).map(([kind, n]) => (
          <div key={kind} className="rounded-md border border-border p-2 bg-card text-center">
            <div className="text-lg font-semibold">{n}</div>
            <div className="text-[11px] text-muted-foreground">{kind.replace("AgentInstance", "agents").replace("AgentWebhook", "webhooks").replace(/([A-Z])/g, " $1").toLowerCase()}</div>
          </div>
        ))}
      </div>

      {/* Agents */}
      {preview.agents?.length > 0 && (
        <div>
          <div className="font-mono text-xs uppercase tracking-wider text-muted-foreground mb-2">Agents</div>
          <div className="rounded-md border border-border overflow-hidden">
            {preview.agents.map((a, i) => (
              <div key={i} className="flex items-center gap-3 px-3 py-2 text-xs border-t border-border">
                <span className="w-40 flex-none"><b>{a.name}</b> <span className="text-muted-foreground">· {a.owner}</span></span>
                <span className={`px-1.5 py-0.5 rounded border text-[10px] font-semibold uppercase ${a.outcome === "connect" ? "border-green-500/50 text-green-400" : a.outcome === "conflict" ? "border-red-500/50 text-red-400" : "border-border text-muted-foreground"}`}>{a.outcome === "connect" ? "Connected" : a.outcome === "conflict" ? "On hold" : a.outcome === "notDeployed" ? "Not deployed" : a.outcome}</span>
                <span className="text-muted-foreground flex-1">{a.outcome === "connect" ? "Namespace exists; will be connected." : a.outcome === "notDeployed" ? "No namespace. Restored stopped." : a.outcome === "conflict" ? "Namespace belongs to another agent." : "Waiting."}</span>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Unknown namespaces */}
      {preview.unknownNamespaces?.length > 0 && (
        <div className="flex items-start gap-2 rounded-md border p-3 text-xs">
          <Info className="h-3.5 w-3.5 mt-0.5 flex-none" />
          <div><b>{preview.unknownNamespaces.length} agent namespace{preview.unknownNamespaces.length > 1 ? "s" : ""} the backup doesn't know</b>: created after the backup. They keep running, unmanaged.</div>
        </div>
      )}

      {/* Storage class replacements */}
      {preview.unresolvedStorageClasses?.length > 0 && (
        <div>
          <div className="font-mono text-xs uppercase tracking-wider text-muted-foreground mb-2">Needs your choice</div>
          {preview.unresolvedStorageClasses.map((sc) => (
            <div key={sc} className="flex items-center gap-3 rounded-md border border-border p-3 text-xs mb-2">
              <div className="flex-1"><b>Storage class <code>{sc}</code></b> <span className="text-muted-foreground">isn't on this cluster.</span></div>
              <Select value={scReplacements[sc] || ""} onValueChange={(v) => setScReplacements((p) => ({ ...p, [sc]: v }))}>
                <SelectTrigger className="w-48"><SelectValue placeholder="Replace with…" /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="standard">standard</SelectItem>
                </SelectContent>
              </Select>
            </div>
          ))}
        </div>
      )}

      {/* Leave out API keys */}
      {preview.apiKeys > 0 && (
        <div className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/8 p-3 text-xs text-amber-200">
          <AlertTriangle className="h-3.5 w-3.5 mt-0.5 flex-none" />
          <div className="flex-1">
            <div><b>API keys revoked and users removed in the last 3 days will work again.</b> The backup has {preview.apiKeys} API keys.</div>
            <div className="flex items-center gap-2 mt-2">
              <Checkbox checked={leaveOutApiKeys} onCheckedChange={(v) => setLeaveOutApiKeys(!!v)} />
              <div><span className="font-semibold">Leave out API keys</span><p className="text-xs opacity-80">Every API key is left out; their owners make new ones. Agents' own keys aren't affected.</p></div>
            </div>
          </div>
        </div>
      )}

      {/* Other differences */}
      {preview.differences?.length > 0 && (
        <div>
          <div className="font-mono text-xs uppercase tracking-wider text-muted-foreground mb-2">Other differences</div>
          <ul className="text-xs text-muted-foreground space-y-1 list-disc pl-4">
            {preview.differences.map((d, i) => <li key={i}><b>{d.field}</b>: backup had <code>{d.backup}</code>, this install has <code>{d.current}</code>.</li>)}
          </ul>
        </div>
      )}
    </div>
  );
}

function RestoreConfirmStep({ preview, leaveOutApiKeys, scReplacements }) {
  if (!preview) return null;
  const agentOutcomes = preview.agents?.reduce((acc, a) => { acc[a.outcome] = (acc[a.outcome] || 0) + 1; return acc; }, {});
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-[150px_1fr] gap-2 text-xs">
        <span className="text-muted-foreground">Agents</span>
        <span>{preview.agents?.length || 0}: {(agentOutcomes?.connect || 0)} connected, {(agentOutcomes?.notDeployed || 0)} not deployed, {(agentOutcomes?.conflict || 0)} on hold</span>
        {Object.entries(scReplacements).filter(([, v]) => v).map(([k, v]) => (
          <React.Fragment key={k}><span className="text-muted-foreground">Storage class</span><span><code>{k}</code> → <code>{v}</code></span></React.Fragment>
        ))}
        <span className="text-muted-foreground">API keys</span>
        <span>{leaveOutApiKeys ? "Left out" : `Restored (${preview.apiKeys || 0})`}</span>
        <span className="text-muted-foreground">Secret values</span>
        <span>{preview.secretValues ? "In the backup" : "Not in the backup"}</span>
      </div>
      <div className="flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/8 p-3 text-xs text-amber-200">
        <AlertTriangle className="h-3.5 w-3.5 mt-0.5 flex-none" />
        <div><b>You'll sign in again, with a password from the backup.</b> AgentHive restarts during the restore, and this install's accounts are replaced by the ones in the file, including yours.</div>
      </div>
      <div className="flex items-start gap-2 rounded-md border p-3 text-xs text-muted-foreground">
        <Info className="h-3.5 w-3.5 mt-0.5 flex-none" />
        <div>While it runs, everyone sees a banner and changes are paused. Agents keep running. Connected agents can't reach AgentHive for a minute or two after the restart, until they get the new certificate authority.</div>
      </div>
    </div>
  );
}

function RestoreRunningStep({ restoreState }) {
  const state = restoreState?.restore;
  const written = state ? restoreCountsWritten(state.counts) : 0;
  const total = state ? restoreCountsTotal(state.counts) : 0;
  return (
    <div className="text-center py-6">
      <Loader2 className="h-8 w-8 animate-spin mx-auto text-accent mb-3" />
      <p className="text-sm font-semibold mb-1">Restoring from backup…</p>
      <p className="text-xs text-muted-foreground">
        {state ? `${state.phase} · ${written} of ${total} objects written` : "Starting…"}
      </p>
      <p className="text-xs text-muted-foreground mt-2">AgentHive will restart automatically. This page will refresh.</p>
    </div>
  );
}

function RestoreReportStep({ restoreState, onDone }) {
  const state = restoreState?.restore;
  if (!state) return <p className="text-sm text-muted-foreground">Loading report…</p>;
  return (
    <div className="space-y-3">
      <div className={`font-semibold text-sm ${state.phase === "incomplete" ? "text-red-400" : "text-emerald-400"}`}>
        {state.phase === "incomplete" ? "The restore is incomplete" : "Restore finished"}
      </div>
      {state.phase === "incomplete" && (
        <p className="text-xs text-muted-foreground">{restoreCountsWritten(state.counts)} of {restoreCountsTotal(state.counts)} objects were written; {state.entries?.filter((e) => e.result === "failed").length || 0} failed.</p>
      )}
      {/* Failed entries */}
      {state.entries?.filter((e) => e.result === "failed").length > 0 && (
        <div className="rounded-md border border-border overflow-hidden text-xs">
          <table className="w-full">
            <thead><tr className="text-muted-foreground font-mono text-[10px] uppercase"><th className="text-left p-2">Object</th><th className="text-left p-2">Reason</th></tr></thead>
            <tbody>{state.entries.filter((e) => e.result === "failed").map((e, i) => (
              <tr key={i} className="border-t border-border"><td className="p-2 font-semibold">{e.kind} <b>{e.name}</b></td><td className="p-2 text-muted-foreground">{e.reason}</td></tr>
            ))}</tbody>
          </table>
        </div>
      )}
      {state.phase === "incomplete" && (
        <p className="text-xs text-muted-foreground">Fix the cause, then finish with the same file. Objects already written are skipped.</p>
      )}
    </div>
  );
}

function restoreCountsWritten(counts) {
  if (!counts) return 0;
  let n = 0;
  for (const results of Object.values(counts)) {
    n += (results.created || 0) + (results.replaced || 0) + (results.unchanged || 0);
  }
  return n;
}

function restoreCountsTotal(counts) {
  if (!counts) return 0;
  let n = 0;
  for (const results of Object.values(counts)) {
    for (const v of Object.values(results)) n += v;
  }
  return n;
}

function RestoreReport({ report, onDismiss }) {
  const entries = report.entries || [];
  const failed = entries.filter((e) => e.result === "failed");
  const skipped = entries.filter((e) => e.result === "skipped");
  return (
    <div className="mt-4 rounded-lg border border-border p-4">
      <h4 className="flex items-center gap-2 text-sm font-semibold mb-3">
        <Check className="h-4 w-4 text-emerald-400" /> Restore finished
      </h4>
      <div className="text-xs text-muted-foreground mb-3 space-y-1">
        {skipped.length > 0 && skipped.map((e, i) => <p key={i}><b>{e.name}</b> is on hold: {e.reason}. <a className="text-accent hover:underline">Open</a></p>)}
      </div>
      <div className="flex gap-2">
        <Button size="sm" variant="secondary" onClick={() => navigator.clipboard?.writeText(JSON.stringify(report, null, 2))}>Copy report</Button>
        <Button size="sm" onClick={onDismiss}>Dismiss report</Button>
      </div>
    </div>
  );
}

// ------------------------------------------------------------------ restore banner

export function RestoreBanner() {
  const [status, setStatus] = useState(null);
  const pollRef = useRef(null);

  useEffect(() => {
    const poll = async () => {
      try {
        const s = await api.getRestoreStatus();
        setStatus(s);
      } catch (err) {
        // During a restart the server may not answer; keep polling.
        // But a 401 means not signed in — don't poll.
        if (err?.status === 401) return;
      }
    };
    poll();
    pollRef.current = setInterval(poll, 10000);
    return () => clearInterval(pollRef.current);
  }, []);

  // Faster polling when active.
  useEffect(() => {
    if (!status?.active) return;
    clearInterval(pollRef.current);
    const fastPoll = async () => {
      try {
        const s = await api.getRestoreStatus();
        setStatus(s);
      } catch (err) {
        if (err?.status === 401) return;
        /* keep polling */
      }
    };
    pollRef.current = setInterval(fastPoll, 3000);
    return () => clearInterval(pollRef.current);
  }, [status?.active]);

  if (!status?.active) return null;

  const isRunning = !["incomplete", "done"].includes(status.phase);
  const counts = status.restore?.counts;
  const written = restoreCountsWritten(counts);
  const total = restoreCountsTotal(counts);

  return (
    <div className={`flex items-center gap-2.5 px-4 py-2 text-xs border-b ${isRunning ? "bg-sky-500/10 text-sky-200 border-sky-500/30" : "bg-red-500/12 text-red-200 border-red-500/40"}`}>
      {isRunning ? <RefreshCw className="h-3.5 w-3.5 animate-spin flex-none" /> : <AlertTriangle className="h-3.5 w-3.5 flex-none" />}
      <span className="flex-1">
        {isRunning
          ? <><b>AgentHive is being restored from a backup.</b> Changes are paused until it's done. Agents keep running.</>
          : <><b>The restore is incomplete.</b> Changes stay paused until an admin finishes it. Agents keep running. <a href="/settings" className="underline">Open Settings</a></>}
      </span>
      {isRunning && <span className="font-mono text-[11px]">{status.phase || "writing"} · {written} of {total}</span>}
    </div>
  );
}
