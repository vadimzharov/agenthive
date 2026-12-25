import React, { useEffect, useMemo, useState } from "react";
import { Button } from "./ui/button";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "./ui/dialog";
import { Input } from "./ui/input";
import { api } from "../lib/api.js";
import { formatBackupBytes } from "../lib/agentBackup.js";
import { generatePassphrase } from "../lib/backupPassphrase.js";

function backupVolumes(instance) {
  if (!instance?.spec) return [];
  const spec = instance.spec;
  return [
    { role: "config", label: "Config", size: spec.storageConfigSize, detail: "Sign-in, sessions and settings" },
    { role: "data", label: "Data", size: spec.storageDataSize, detail: "Application data and caches" },
    { role: "workspace", label: "Workspace", size: spec.storageWorkspaceSize, detail: "Repositories and work in progress" },
  ].filter((volume) => volume.size);
}

export function AgentBackupDialog({ instance, open, onOpenChange }) {
  const volumes = useMemo(() => backupVolumes(instance), [instance]);
  const [selected, setSelected] = useState(() => volumes.map((volume) => volume.role));
  const [passphrase, setPassphrase] = useState("");
  const [repeat, setRepeat] = useState("");
  const [saved, setSaved] = useState(false);
  const [generated, setGenerated] = useState(false);
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const totalBytes = volumes.reduce((sum, volume) => sum + parseSize(volume.size), 0);
  useEffect(() => { if (!open) { setPassphrase(""); setRepeat(""); setSaved(false); setGenerated(false); setError(""); } }, [open]);
  const valid = passphrase.length >= 16 && (generated ? saved : passphrase === repeat);

  function toggle(role) { setSelected((current) => current.includes(role) ? current.filter((item) => item !== role) : [...current, role]); }
  function generate() { setPassphrase(generatePassphrase()); setRepeat(""); setGenerated(true); setSaved(false); setCopied(false); }
  async function copyPassphrase() {
    try { await navigator.clipboard.writeText(passphrase); setCopied(true); }
    catch { setError("Could not copy the passphrase. Select and copy it manually."); }
  }
  async function download(event) {
    event.preventDefault(); setBusy(true); setError("");
    try {
      const options = { passphrase };
      if (selected.length !== volumes.length) options.volumes = selected;
      const result = await api.createInstanceBackup(instance.spec.id, options);
      onOpenChange(false);
      window.location.assign(result.downloadUrl);
    } catch (err) { setError(err.message); setBusy(false); }
  }
  if (!instance) return null;

  return <Dialog open={open} onOpenChange={onOpenChange}><DialogContent>
    <DialogHeader title={`Back up ${instance.spec.name}`} description="Downloads one encrypted file with this agent’s settings and selected volume files. AgentHive keeps no copy." />
    <form onSubmit={download}><DialogBody className="space-y-4">
      <fieldset className="space-y-3"><legend className="mb-2 text-xs font-semibold uppercase text-muted-foreground">Volumes</legend>{volumes.map((volume) => <label key={volume.role} className="flex gap-2 text-sm"><input type="checkbox" checked={selected.includes(volume.role)} onChange={() => toggle(volume.role)} /><span><b>{volume.label}</b> · {volume.size}<span className="block text-xs text-muted-foreground">{volume.detail}</span></span></label>)}</fieldset>
      <p className="rounded-md border border-amber-500/40 bg-amber-500/10 p-3 text-sm text-amber-200"><b>{instance.phase === "Stopped" ? `${instance.spec.name} stays stopped while the file downloads.` : `${instance.spec.name} is stopped while the file downloads.`}</b> About {formatBackupBytes(totalBytes)} · up to roughly {Math.max(1, Math.ceil(totalBytes * 8 / 50_000_000 / 60))} minutes at 50 Mbit/s. Its terminal and web tools disconnect until the download ends.</p>
      <div className="grid gap-3 sm:grid-cols-2"><label className="text-sm">Passphrase<Input className="mt-1" type={generated ? "text" : "password"} autoComplete="new-password" value={passphrase} onChange={(event) => { setPassphrase(event.target.value); setGenerated(false); setSaved(false); }} /></label>{generated && <Button type="button" variant="secondary" className="self-end" onClick={copyPassphrase}>{copied ? "Copied" : "Copy"}</Button>}{!generated && <label className="text-sm">Repeat passphrase<Input className="mt-1" type="password" autoComplete="new-password" value={repeat} onChange={(event) => setRepeat(event.target.value)} /></label>}</div>
      <div className="flex flex-wrap items-center gap-3 text-xs"><span>At least 16 characters.</span><Button type="button" variant="ghost" size="sm" onClick={generate}>Generate one</Button>{generated && <label className="flex items-center gap-2"><input type="checkbox" checked={saved} onChange={(event) => setSaved(event.target.checked)} /> I’ve saved this passphrase somewhere safe</label>}</div>
      <p className="rounded-md bg-muted p-3 text-xs text-muted-foreground">If you lose this passphrase, the file is useless. AgentHive does not store it.</p>{error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    </DialogBody><DialogFooter><Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>Cancel</Button><Button type="submit" disabled={!valid || !selected.length || busy}>{busy ? "Preparing…" : "Stop agent and download"}</Button></DialogFooter></form>
  </DialogContent></Dialog>;
}

function parseSize(size = "") {
  const match = size.match(/^(\d+(?:\.\d+)?)(Ki|Mi|Gi|Ti)$/);
  if (!match) return 0;
  return Number(match[1]) * 1024 ** ({ Ki: 1, Mi: 2, Gi: 3, Ti: 4 }[match[2]]);
}
