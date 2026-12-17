import React, { useEffect, useMemo, useState } from "react";
import { Button } from "./ui/button";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "./ui/dialog";
import { Input } from "./ui/input";
import { api } from "../lib/api.js";
import { formatBackupBytes, uploadAgentRestore } from "../lib/agentBackup.js";

const MiB = 1024 * 1024;

export function NewAgentBackupDialog({ open, onOpenChange, onCreated, instances = [] }) {
  const [file, setFile] = useState(null);
  const [passphrase, setPassphrase] = useState("");
  const [name, setName] = useState("");
  const [plan, setPlan] = useState(null);
  const [credentials, setCredentials] = useState([]);
  const [choices, setChoices] = useState({});
  const [progress, setProgress] = useState(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!open) {
      setFile(null); setPassphrase(""); setName(""); setPlan(null); setChoices({}); setProgress(null); setError("");
      return;
    }
    api.listCredentials({ attachable: true }).then(setCredentials).catch(() => setCredentials([]));
  }, [open]);

  const previewOptions = useMemo(() => ({ name, credentials: choices }), [name, choices]);
  async function readBackup(selected = file, secret = passphrase, opts = previewOptions) {
    if (!selected || !secret) return;
    setBusy(true); setError(""); setPlan(null);
    try {
      const result = await uploadAgentRestore("/api/instance-restores/preview", selected.slice(0, MiB, selected.type), { ...opts, passphrase: secret });
      setPlan(result);
      if (!name) setName(result.name);
    } catch (err) { setError(err.message); }
    finally { setBusy(false); }
  }
  function chooseFile(selected) { setFile(selected); setPlan(null); setChoices({}); setName(""); setError(""); }
  const duplicate = !!name && instances.some((instance) => instance.spec.name === name);
  const resolved = !!plan && plan.nameAvailable && !plan.unresolved && !duplicate;

  async function create(event) {
    event.preventDefault(); if (!file || !resolved) return;
    setBusy(true); setProgress(0); setError("");
    try {
      const restored = await uploadAgentRestore("/api/instances/restore", file, { ...previewOptions, passphrase, planChecksum: plan.checksum }, setProgress);
      onCreated?.(restored); onOpenChange(false);
    } catch (err) { setError(err.message); }
    finally { setBusy(false); }
  }

  return <Dialog open={open} onOpenChange={onOpenChange}><DialogContent size="xl">
    <DialogHeader title="New instance from a backup file" description="The new agent gets the settings and files from the backup, with a new address, passwords and AgentHive key." />
    <form onSubmit={create}>
      <DialogBody className="space-y-4">
        <label className="block text-sm font-medium">Name<Input className="mt-1" value={name} onChange={(event) => { setName(event.target.value); setPlan(null); }} placeholder="Name from the backup" /></label>
        <label className="block rounded-lg border border-dashed border-border p-5 text-center text-sm text-muted-foreground">{file ? `${file.name} · ${formatBackupBytes(file.size)}` : "Choose an agent backup file"}<input className="mt-3 block w-full text-xs" type="file" accept=".agent.tar.gz.age" onChange={(event) => chooseFile(event.target.files?.[0] || null)} /></label>
        <label className="block text-sm font-medium">Passphrase<Input className="mt-1" type="password" autoComplete="off" value={passphrase} onChange={(event) => { setPassphrase(event.target.value); setPlan(null); }} /></label>
        <div className="flex gap-2"><Button type="button" variant="secondary" disabled={!file || !passphrase || busy} onClick={() => readBackup()}>Read backup preview</Button>{duplicate && <span role="alert" className="self-center text-sm text-destructive">An agent with this name already exists.</span>}</div>
        {plan && <section className="space-y-3 rounded-md border border-border p-3 text-sm"><p><b>{plan.agent?.name || plan.name}</b> · {plan.agent?.agentType || "Agent"} · {plan.agent?.mode || "persistent"}</p><p className="text-muted-foreground">Volumes are filled before the agent starts.</p>
          <ul className="space-y-1">{plan.volumes?.map((volume) => <li key={volume.role}>{volume.role}: {formatBackupBytes(volume.usedBytes)} · {volume.restoreSize}{volume.raised ? " (size increased)" : ""}</li>)}</ul>
          {plan.credentials?.map((credential) => <label key={credential.id} className="block">{credential.name || credential.kind}<select className="ml-2 rounded border border-border bg-background p-1" value={choices[credential.id] ?? (credential.available ? credential.id : "")} onChange={(event) => { setChoices((current) => ({ ...current, [credential.id]: event.target.value })); setPlan(null); }}><option value="">Leave out</option>{credentials.filter((item) => item.kind === credential.kind).map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}</select></label>)}
          {plan.leftOutCapabilities?.length > 0 && <p>Capabilities left out: {plan.leftOutCapabilities.join(", ")}</p>}{plan.warnings?.map((warning) => <p key={warning} className="text-amber-300">{warning}</p>)}</section>}
        {progress !== null && <progress className="w-full" max="1" value={progress} aria-label="Upload progress" />}{error && <p role="alert" className="text-sm text-destructive">{error}{/upload|ingress|connection/i.test(error) && <> <a className="underline" href="/docs/admin/install/#file-uploads" target="_blank" rel="noreferrer">Check the install guide’s ingress upload settings.</a></>}</p>}
      </DialogBody>
      <DialogFooter><span className="mr-auto text-xs text-muted-foreground">{file ? `Uploads ${formatBackupBytes(file.size)}. Keep this tab open until it’s done.` : "Only the start of the file is read for preview."}</span><Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button><Button type="submit" disabled={busy || !resolved}>{busy ? "Creating…" : "Create from backup"}</Button></DialogFooter>
    </form>
  </DialogContent></Dialog>;
}
