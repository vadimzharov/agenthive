import React, { useEffect, useMemo, useRef, useState } from "react";
import { Button } from "./ui/button";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "./ui/dialog";
import { Input } from "./ui/input";
import { api } from "../lib/api.js";
import { formatBackupBytes, uploadAgentRestore } from "../lib/agentBackup.js";
import { BackupFileDrop } from "./BackupFileDrop.jsx";

const MiB = 1024 * 1024;

export function NewAgentBackupDialog({ open, onOpenChange, onCreated, instances = [] }) {
  const [file, setFile] = useState(null);
  const [passphrase, setPassphrase] = useState("");
  const [name, setName] = useState("");
  const [plan, setPlan] = useState(null);
  const [planSignature, setPlanSignature] = useState("");
  const [previewing, setPreviewing] = useState(false);
  const previewRequest = useRef(0);
  const [credentials, setCredentials] = useState([]);
  const [choices, setChoices] = useState({});
  const [progress, setProgress] = useState(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!open) {
      setFile(null); setPassphrase(""); setName(""); setPlan(null); setPlanSignature(""); setChoices({}); setProgress(null); setError("");
      return;
    }
    api.listCredentials({ attachable: true }).then(setCredentials).catch(() => setCredentials([]));
  }, [open]);

  const previewOptions = useMemo(() => ({ name, credentials: choices }), [name, choices]);
  useEffect(() => {
    if (!open || !file || !passphrase) { setPreviewing(false); return undefined; }
    setPreviewing(true);
    const request = ++previewRequest.current;
    const signature = JSON.stringify([name, passphrase, choices]);
    const timer = setTimeout(async () => {
      setError("");
      try {
        const result = await uploadAgentRestore("/api/instance-restores/preview", file.slice(0, MiB, file.type), { name, credentials: choices, passphrase });
        if (request !== previewRequest.current) return;
        setPlan(result);
        setPlanSignature(signature);
        if (!name) setName(result.name);
      } catch (err) {
        if (request === previewRequest.current) setError(err.message);
      } finally {
        if (request === previewRequest.current) setPreviewing(false);
      }
    }, 500);
    return () => { clearTimeout(timer); previewRequest.current += 1; };
  }, [open, file, passphrase, name, choices]);

  function chooseFile(selected) { setFile(selected); setPlan(null); setPlanSignature(""); setChoices({}); setName(""); setError(""); }
  const duplicate = !!name && instances.some((instance) => instance.spec.name === name);
  const currentSignature = JSON.stringify([name, passphrase, choices]);
  const resolved = !!plan && planSignature === currentSignature && !previewing && plan.nameAvailable && !plan.unresolved && !duplicate;

  async function create(event) {
    event.preventDefault(); if (!file || !resolved) return;
    setBusy(true); setProgress(0); setError("");
    try {
      const restored = await uploadAgentRestore("/api/instances/restore", file, { ...previewOptions, passphrase, planChecksum: plan.checksum }, setProgress);
      onCreated?.(restored); onOpenChange(false);
    } catch (err) { setError(err.status === 400 && /entry/i.test(err.message) ? `${err.message} The new agent was deleted.` : err.message); }
    finally { setBusy(false); }
  }

  return <Dialog open={open} onOpenChange={onOpenChange}><DialogContent size="xl">
    <DialogHeader title="New instance from a backup file" description="The new agent gets the settings and files from the backup, with a new address, passwords and AgentHive key." />
    <form onSubmit={create}>
      <DialogBody className="space-y-4">
        <label className="block text-sm font-medium">Name<Input className="mt-1" value={name} onChange={(event) => setName(event.target.value)} placeholder="Name from the backup" /></label>
        <BackupFileDrop file={file} onFile={chooseFile} />
        <label className="block text-sm font-medium">Passphrase<Input className="mt-1" type="password" autoComplete="off" value={passphrase} onChange={(event) => setPassphrase(event.target.value)} /></label>
        <div className="flex gap-2">{previewing && <span className="text-sm text-muted-foreground">Reading backup preview…</span>}{duplicate && <span role="alert" className="self-center text-sm text-destructive">An agent with this name already exists.</span>}</div>
        {plan && <section aria-busy={previewing} className={`space-y-3 rounded-md border border-border p-3 text-sm transition-opacity ${previewing || planSignature !== currentSignature ? "opacity-50" : "opacity-100"}`}><p><b>{plan.agent?.name || plan.name}</b> · {plan.agent?.agentType || "Agent"} · {plan.agent?.mode || "persistent"}</p><p className="text-muted-foreground">Volumes are filled before the agent starts.</p>
          <ul className="space-y-1">{plan.volumes?.map((volume) => <li key={volume.role}>{volume.role}: {formatBackupBytes(volume.usedBytes)} · {volume.restoreSize}{volume.raised ? " (size increased)" : ""}</li>)}</ul>
          {plan.credentials?.map((credential) => <div key={credential.id} className="block">{credential.name || credential.kind}{credential.available ? <span className="ml-2 text-muted-foreground">Attached</span> : <select aria-label={`Replacement for ${credential.name || credential.kind}`} className="ml-2 rounded border border-border bg-background p-1" value={choices[credential.id] ?? ""} onChange={(event) => setChoices((current) => ({ ...current, [credential.id]: event.target.value }))}><option value="">Leave out</option>{credentials.filter((item) => item.kind === credential.kind).map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</select>}</div>)}
          {plan.leftOutCapabilities?.length > 0 && <p>Capabilities left out: {plan.leftOutCapabilities.join(", ")}</p>}{plan.warnings?.map((warning) => <p key={warning} className="text-amber-300">{warning}</p>)}</section>}
        {progress !== null && (progress >= 1 ? <p className="text-sm text-muted-foreground">Uploaded. Filling the volumes; this can take a few minutes.</p> : <progress className="w-full" max="1" value={progress} aria-label="Upload progress" />)}{error && <p role="alert" className="text-sm text-destructive">{error}{/upload|ingress|connection/i.test(error) && <> <a className="underline" href="/docs/admin/install/#file-uploads" target="_blank" rel="noreferrer">Check the install guide’s ingress upload settings.</a></>}</p>}
      </DialogBody>
      <DialogFooter><span className="mr-auto text-xs text-muted-foreground">{file ? `Uploads ${formatBackupBytes(file.size)}. Keep this tab open until it’s done.` : "Only the start of the file is read for preview."}</span><Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button><Button type="submit" disabled={busy || !resolved}>{busy ? "Creating…" : "Create from backup"}</Button></DialogFooter>
    </form>
  </DialogContent></Dialog>;
}
