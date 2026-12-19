import React, { useEffect, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { SettingsTile } from "./ui/settings-tile";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Field } from "./ui/label";
import { Input, Textarea } from "./ui/input";
import { Button } from "./ui/button";
import { Select, SelectTrigger, SelectContent, SelectItem, SelectValue } from "./ui/select";
import { Checkbox } from "./ui/checkbox";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "./ui/dialog";
import { api } from "../lib/api";
import { RESOURCE_FIELDS, resourceTileRows, resourceTileSavePayload } from "../lib/agentResourceDefaults";
import { quotaUsageRows, quotaOwnerSuggestions } from "../lib/agentQuota";
import { DOCS } from "../lib/docsLinks";
import { ownerLabel } from "../lib/owner";
import { BackupRestoreTile } from "./BackupRestore";

// Each settings concern gets its own <SettingsTile> below, stacked in this
// page -- AgentImagesTile is the first; a future one (e.g. quotas,
// notifications) is just another tile added to the list, not a rework of
// this page.
export function SettingsPage({ authMode }) {
  return (
    <div>
      <div className="mb-6">
        <h2 className="text-lg font-semibold">Settings</h2>
        <p className="text-sm text-muted-foreground mt-0.5">Fleet-wide configuration, grouped by concern. <a href={DOCS.settingsPage} target="_blank" rel="noopener" className="text-accent hover:underline text-xs">Learn more</a></p>
      </div>

      <div className="space-y-6">
        <BackupRestoreTile isAdmin />
        <AgentQuotaTile authMode={authMode} />
        <AgentImagesTile />
        <TaskHandoffTile />
        <AgentResourcesTile />
        <DomainTile />
        <RoutingTile />
        <SettingsTile title="Network" description="Configure fleet ingress, agent egress, and reusable egress presets.">
          <a href="/network" className="inline-flex h-9 items-center rounded-md bg-accent px-4 text-sm font-medium text-accent-foreground hover:bg-accent/90">Open Network settings</a>
        </SettingsTile>
        <StorageClassTile />
        <StorageDefaultsTile />
        <LLMEndpointsTile />
        <NodeSchedulingTile />
        <UserFieldGatingTile />
        <APIKeyExpiryTile />
        <InternalTLSTile />
        <AgentMetricsTile />
        <OwnersTile />
      </div>
    </div>
  );
}

function AgentQuotaTile({ authMode }) {
  const [settings, setSettings] = useState({ defaultLimit: null, overrides: {} });
  const [owners, setOwners] = useState([]);
  const [owner, setOwner] = useState("");
  const [limit, setLimit] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  useEffect(() => {
    if (authMode === "none") { setLoading(false); return; }
    Promise.all([api.getAgentQuotaSettings(), api.listOwners()]).then(([value, rows]) => {
      setSettings({ defaultLimit: value.defaultLimit ?? null, overrides: value.overrides || {} }); setOwners(rows || []);
    }).catch((err) => setError(err.message)).finally(() => setLoading(false));
  }, [authMode]);
  async function save() {
    setSaving(true); setError(""); setSaved(false);
    try { setSettings(await api.setAgentQuotaSettings({ defaultLimit: settings.defaultLimit === "" ? null : settings.defaultLimit == null ? null : Number(settings.defaultLimit), overrides: Object.fromEntries(Object.entries(settings.overrides).map(([key, value]) => [key, value === "" ? null : value == null ? null : Number(value)])) })); setSaved(true); }
    catch (err) { setError(err.message); } finally { setSaving(false); }
  }
  function addOverride() {
    const key = owner.trim(); if (!key) return;
    setSettings((current) => ({ ...current, overrides: { ...current.overrides, [key]: limit === "" ? null : Number(limit) } })); setOwner(""); setLimit(""); setSaved(false);
  }
  return <SettingsTile title="Agent quota" description="Limit how many agents each user can have at once." footer={authMode === "none" ? null : <><Button onClick={save} disabled={saving || loading}>{saving ? "Saving…" : "Save"}</Button>{saved && <span className="text-sm text-muted-foreground">Saved.</span>}{error && <span role="alert" className="text-sm text-destructive">{error}</span>}</>}>
    {authMode === "none" ? <p className="text-sm text-muted-foreground">Quotas are off when sign-in is off (auth.mode: none).</p> : loading ? <p className="py-4 text-sm text-muted-foreground">Loading…</p> : <div className="space-y-4">
      <Field label="Default limit" hint="Agents a user may have at once. Admins are never limited. Finished task agents don't count."><Input type="number" min="0" max="10000" value={settings.defaultLimit ?? ""} onChange={(e) => { setSettings((s) => ({ ...s, defaultLimit: e.target.value === "" ? null : e.target.value })); setSaved(false); }}/></Field>
      <div><p className="mb-2 text-sm font-medium">Overrides</p><Table><Thead><Tr><Th>Owner</Th><Th>Limit</Th><Th>In use</Th><Th /></Tr></Thead><Tbody>{Object.entries(settings.overrides).map(([subject, value]) => <Tr key={subject}><Td><code>{subject}</code></Td><Td><Input aria-label={`Limit for ${subject}`} type="number" min="0" max="10000" value={value ?? ""} onChange={(e) => setSettings((s) => ({ ...s, overrides: { ...s.overrides, [subject]: e.target.value === "" ? null : e.target.value } }))}/></Td><Td>{owners.find((o) => o.subject === subject)?.agentsUsed ?? 0}</Td><Td><Button variant="ghost" onClick={() => setSettings((s) => { const next = { ...s.overrides }; delete next[subject]; return { ...s, overrides: next }; })}>Remove</Button></Td></Tr>)}</Tbody></Table></div>
      <div className="flex flex-wrap items-end gap-2"><Field label="Owner"><Input list="agent-quota-owners" value={owner} onChange={(e) => setOwner(e.target.value)} placeholder="local:alice"/><datalist id="agent-quota-owners">{quotaOwnerSuggestions(owners).map((o) => <option key={o.subject} value={o.subject}>{o.name || o.subject}</option>)}</datalist></Field><Field label="Limit"><Input type="number" min="0" max="10000" value={limit} onChange={(e) => setLimit(e.target.value)} placeholder="Unlimited"/></Field><Button variant="secondary" onClick={addOverride} disabled={!owner.trim()}>Add override</Button></div>
      <p className="text-xs text-muted-foreground">The owner's subject, for example local:alice. Users who haven't created anything yet aren't in the list.</p>
      <div><p className="mb-2 text-sm font-medium">Usage</p><Table><Thead><Tr><Th>Owner</Th><Th>Agents used</Th><Th>Limit</Th></Tr></Thead><Tbody>{quotaUsageRows(owners).map((r) => <Tr key={r.subject}><Td>{r.label}{r.role === "admin" ? " · admin" : ""}</Td><Td>{r.agentsUsed ?? 0}</Td><Td>{r.limitDisplay}</Td></Tr>)}</Tbody></Table></div>
    </div>}
  </SettingsTile>;
}

function TaskHandoffTile() {
  const [maxBytes, setMaxBytes] = useState(8192);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  useEffect(() => { api.getTaskHandoffSettings().then((value) => setMaxBytes(value.maxBytes)).catch((err) => setError(err.message)).finally(() => setLoading(false)); }, []);
  async function handleSave() {
    setSaving(true); setError("");
    try { const value = await api.setTaskHandoffSettings(Number(maxBytes)); setMaxBytes(value.maxBytes); setSaved(true); }
    catch (err) { setError(err.message); }
    finally { setSaving(false); }
  }
  return <SettingsTile title="Task handoff size" description="Maximum size of the Markdown handoff an agent can return. Changes apply to tasks started afterward." footer={<><Button onClick={handleSave} disabled={saving || loading}>{saving ? "Saving…" : "Save"}</Button>{saved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}{error && <span className="text-sm text-destructive">{error}</span>}</>}>
    {loading ? <p className="py-4 text-sm text-muted-foreground">Loading…</p> : <Select value={String(maxBytes)} onValueChange={(value) => { setMaxBytes(Number(value)); setSaved(false); }}><SelectTrigger className="max-w-xs"><SelectValue /></SelectTrigger><SelectContent><SelectItem value="8192">8 KiB</SelectItem><SelectItem value="16384">16 KiB</SelectItem></SelectContent></Select>}
  </SettingsTile>;
}

function AgentMetricsTile() {
  const [status, setStatus] = useState(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let active = true;
    const load = () => api.getMetricsStatus().then((value) => { if (active) { setStatus(value); setError(""); } }).catch((e) => { if (active) setError(e.message); });
    load(); const timer = setInterval(load, 30000);
    return () => { active = false; clearInterval(timer); };
  }, []);
  const fmtBytes = (n) => { if (!n) return "0 B"; const units = ["B", "KiB", "MiB", "GiB", "TiB"]; const i = Math.min(units.length - 1, Math.floor(Math.log(n) / Math.log(1024))); return `${(n / 1024 ** i).toFixed(i > 1 ? 1 : 0)} ${units[i]}`; };
  const time = (value) => value ? new Date(value).toLocaleTimeString() : "—";
  const used = status?.storage?.usedBytes || 0, size = status?.storage?.sizeBytes || 0;
  const pct = size ? Math.min(100, used / size * 100) : 0;
  const unavailable = status?.enabled && status?.available === false;
  return <SettingsTile title="Agent metrics" description={<>CPU and memory history for every agent, collected from the cluster's metrics-server and shown on each agent's Metrics tab. Set in the agenthive chart (<code>metrics.*</code>); read-only here. <a href={DOCS.settingsPage} target="_blank" rel="noopener" className="text-accent hover:underline">Learn more</a></>}>
    {!status && !error ? <p className="text-sm text-muted-foreground">Loading…</p> : error ? <p className="text-sm text-destructive">{error}</p> : <dl className="grid max-w-3xl grid-cols-[minmax(120px,160px)_1fr] gap-x-4 gap-y-2 text-xs">
      <dt className="text-muted-foreground">Status</dt><dd className={unavailable ? "text-amber-400" : status.enabled ? "text-emerald-400" : "text-muted-foreground"}>{!status.enabled ? "Off" : unavailable ? `⚠ Not collecting since ${time(status.lastCollection?.at)}` : "Collecting"}</dd>
      {!status.enabled ? <><dt className="text-muted-foreground">To turn on</dt><dd>Set <code>metrics.enabled: true</code> in the agenthive chart and upgrade. <a href={DOCS.settingsPage} target="_blank" rel="noopener" className="text-accent hover:underline">How</a></dd></> : <>
        <dt className="text-muted-foreground">Source</dt><dd>{status.source}</dd><dt className="text-muted-foreground">Interval</dt><dd>every {status.interval}</dd><dt className="text-muted-foreground">Retention</dt><dd>{status.retention}</dd>
        {unavailable && <><dt className="text-muted-foreground">Reason</dt><dd className="break-all font-mono text-[11px]">{status.reason}</dd></>}
        <dt className="text-muted-foreground">Last collection</dt><dd>{status.lastCollection ? `${time(status.lastCollection.at)} · ${status.lastCollection.agents} agents, ${status.lastCollection.containers} containers · took ${(status.lastCollection.durationMs / 1000).toFixed(1)} s` : "Waiting for first collection"}</dd>
        <dt className="text-muted-foreground">Last cleanup</dt><dd>{status.lastCleanup ? `${time(status.lastCleanup.at)} · removed history of ${status.lastCleanup.removedAgents} deleted agent${status.lastCleanup.removedAgents === 1 ? "" : "s"}` : "—"}</dd>
        <dt className="text-muted-foreground">Backing filesystem</dt><dd><div className="flex max-w-md items-center gap-3"><div className="h-2 flex-1 overflow-hidden rounded bg-muted"><div className={`h-full ${pct > 80 ? "bg-amber-400" : "bg-purple-400"}`} style={{ width: `${pct}%` }}/></div><span className="whitespace-nowrap">{fmtBytes(used)} of {fmtBytes(size)} used</span></div></dd>
      </>}
    </dl>}
  </SettingsTile>;
}

function APIKeyExpiryTile() {
  const [settings, setSettings] = useState({ defaultExpiryDays: 30, maxExpiryDays: 90 });
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api.getAPIKeyExpirySettings().then(setSettings).catch((err) => setError(err.message)).finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      setSettings(await api.setAPIKeyExpirySettings({
        defaultExpiryDays: Number(settings.defaultExpiryDays),
        maxExpiryDays: Number(settings.maxExpiryDays),
      }));
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="API key expiry"
      description="Set the default lifetime for new API keys and the maximum lifetime users can request."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>{saving ? "Saving…" : "Save"}</Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? <p className="text-sm text-muted-foreground py-4">Loading…</p> : (
        <div className="grid max-w-lg grid-cols-2 gap-4">
          <Field label="Default expiry (days)"><Input type="number" min="1" value={settings.defaultExpiryDays} onChange={(event) => { setJustSaved(false); setSettings((current) => ({ ...current, defaultExpiryDays: event.target.value })); }} /></Field>
          <Field label="Maximum expiry (days)"><Input type="number" min="1" value={settings.maxExpiryDays} onChange={(event) => { setJustSaved(false); setSettings((current) => ({ ...current, maxExpiryDays: event.target.value })); }} /></Field>
        </div>
      )}
    </SettingsTile>
  );
}

function InternalTLSTile() {
  const [status, setStatus] = useState(null);
  const [error, setError] = useState("");
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [retireConfirmOpen, setRetireConfirmOpen] = useState(false);
  const [retiring, setRetiring] = useState(false);
  const loadStatus = async () => {
    const value = await api.getInternalTLSStatus();
    setStatus(value);
    setError("");
  };
  useEffect(() => {
    let mounted = true;
    const load = () => api.getInternalTLSStatus().then((value) => { if (mounted) { setStatus(value); setError(""); } }).catch((err) => { if (mounted) setError(err.message); });
    load();
    const timer = setInterval(load, 30000);
    return () => { mounted = false; clearInterval(timer); };
  }, []);
  const builtIn = status?.activeSource === "builtin" || status?.mode === "built-in";
  const unavailableReason = status?.rotationUnavailableReason === "cert_manager"
    ? "cert-manager manages this certificate."
    : status?.rotationUnavailableReason === "switch_in_progress"
      ? "A CA switch is in progress."
      : "";
  const date = (value) => value ? new Date(value).toLocaleString() : "—";
  async function rotate() {
    setRotating(true);
    setError("");
    try {
      await api.rotateInternalTLSCA();
      setConfirmOpen(false);
      await loadStatus();
    } catch (err) {
      if (err.status === 409) setError(err.message);
      else setError(err.message);
    } finally {
      setRotating(false);
    }
  }
  async function retireNow() {
    setRetiring(true);
    setError("");
    try {
      await api.retireInternalTLSCA();
      setRetireConfirmOpen(false);
      await loadStatus();
    } catch (err) {
      if (err.status === 409) setError(err.message);
      else setError(err.message);
    } finally {
      setRetiring(false);
    }
  }
  return (
    <SettingsTile title="Internal TLS" description="Certificate source and trust transition status for AgentHive's in-cluster HTTPS endpoint.">
      {!status && !error ? <p className="text-sm text-muted-foreground">Loading…</p> : !status ? <p className="text-sm text-destructive">{error}</p> : (
        <>
        <dl className="grid max-w-2xl grid-cols-2 gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Mode</dt><dd>{status.mode}</dd>
          <dt className="text-muted-foreground">Ready</dt><dd>{status.ready ? "Yes" : "No"}</dd>
          <dt className="text-muted-foreground">Status</dt><dd>{status.reason || "Certificate source is ready"}</dd>
          <dt className="text-muted-foreground">Transition</dt><dd>{status.phase}</dd>
          <dt className="text-muted-foreground">Serving source</dt><dd>{status.activeSource} ({status.activeSecret})</dd>
          <dt className="text-muted-foreground">CA fingerprints</dt><dd className="break-all">{status.oldCAFingerprint || "—"} / {status.newCAFingerprint || status.activeCAFingerprint || "—"}</dd>
          {status.switchInProgress && <><dt className="text-muted-foreground">Switch</dt><dd>CA rotation in progress · {status.phase}</dd></>}
          <dt className="text-muted-foreground">Published</dt><dd>{date(status.publishedAt)}</dd>
          <dt className="text-muted-foreground">Retire old CA</dt><dd>{date(status.retireAt)}</dd>
          {builtIn && <><dt className="text-muted-foreground">CA expires</dt><dd>{date(status.caExpiresAt)}</dd><dt className="text-muted-foreground">Automatic rotation</dt><dd>{date(status.automaticRotationAt)}</dd></>}
        </dl>
        <div className="mt-4 flex items-center gap-3">
          <Button onClick={() => setConfirmOpen(true)} disabled={!status.rotationAvailable || rotating}>Rotate CA</Button>
          {status.retireAvailable && <Button variant="secondary" onClick={() => setRetireConfirmOpen(true)} disabled={retiring}>Retire old CA now</Button>}
          {!status.rotationAvailable && unavailableReason && <span className="text-sm text-muted-foreground">{unavailableReason}</span>}
          {error && <span role="alert" className="text-sm text-destructive">{error}</span>}
        </div>
        </>
      )}
      <Dialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <DialogContent>
          <DialogHeader title="Rotate the in-cluster CA?" />
          <DialogBody><p className="text-sm text-muted-foreground">AgentHive creates a new CA and serves a certificate from it once every agent namespace has it. Agents trust both CAs until 24 hours after the switch. A long-running program that loaded the CA file before the rotation fails once the new certificate is served, and needs a restart.</p></DialogBody>
          <DialogFooter><Button variant="secondary" onClick={() => setConfirmOpen(false)}>Cancel</Button><Button onClick={rotate} disabled={rotating}>{rotating ? "Rotating…" : "Rotate CA"}</Button></DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={retireConfirmOpen} onOpenChange={setRetireConfirmOpen}>
        <DialogContent>
          <DialogHeader title="Retire the old CA now?" />
          <DialogBody><p className="text-sm text-muted-foreground">The old CA is removed from every agent's trust bundle immediately. Programs that haven't re-read the CA file since the switch will fail TLS to AgentHive until they reload it.</p></DialogBody>
          <DialogFooter><Button variant="secondary" onClick={() => setRetireConfirmOpen(false)}>Cancel</Button><Button onClick={retireNow} disabled={retiring}>{retiring ? "Retiring…" : "Retire old CA now"}</Button></DialogFooter>
        </DialogContent>
      </Dialog>
    </SettingsTile>
  );
}

// Radix Select rejects an item value of "" (reserved for "no selection"),
// so the "use the cluster's default StorageClass" choice needs a stand-in
// sentinel -- same pattern InstanceDialog.jsx uses for its "— none —"
// credential option.
const CLUSTER_DEFAULT = "__cluster_default__";

function StorageClassTile() {
  const [classes, setClasses] = useState([]);
  const [value, setValue] = useState(CLUSTER_DEFAULT);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getStorageClassSettings()
      .then((s) => {
        setClasses(s.storageClasses || []);
        setValue(s.storageClassName || CLUSTER_DEFAULT);
      })
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setStorageClassSettings(value === CLUSTER_DEFAULT ? "" : value);
      setValue(saved.storageClassName || CLUSTER_DEFAULT);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Storage"
      description="StorageClass used for every instance's persistent volumes (config/data/workspace, code-server, buildkitd cache, registry), across all agent types -- one class for all of them. Only applies to instances created from now on: an existing instance keeps whatever StorageClass it was created with, since Kubernetes won't let that change on a running volume."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="max-w-sm">
          <Select
            value={value}
            onValueChange={(v) => {
              setJustSaved(false);
              setValue(v);
            }}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={CLUSTER_DEFAULT}>— cluster default —</SelectItem>
              {classes.map((c) => (
                <SelectItem key={c.name} value={c.name}>
                  {c.name}
                  {c.isDefault ? " (cluster default)" : ""}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      )}
    </SettingsTile>
  );
}

function StorageDefaultsTile() {
  const [settings, setSettings] = useState({ storageConfigSize: "", storageDataSize: "", storageWorkspaceSize: "", temporaryWorkspaceSize: "" });
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  useEffect(() => { api.getStorageDefaults().then(setSettings).catch((err) => setError(err.message)).finally(() => setLoading(false)); }, []);
  async function handleSave() {
    setSaving(true); setError("");
    try { setSettings(await api.setStorageDefaults(settings)); setSaved(true); }
    catch (err) { setError(err.message); }
    finally { setSaving(false); }
  }
  return <SettingsTile title="Default PVC sizes" description="Defaults for config, data, and workspace volumes on new instances. Existing instances keep their recorded sizes." footer={<><Button onClick={handleSave} disabled={saving || loading}>{saving ? "Saving…" : "Save"}</Button>{saved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}{error && <span className="text-sm text-destructive">{error}</span>}</>}>
    {loading ? <p className="text-sm text-muted-foreground py-4">Loading…</p> : <div className="grid max-w-lg grid-cols-2 gap-4">{[["storageConfigSize", "Config"], ["storageDataSize", "Data"], ["storageWorkspaceSize", "Workspace"], ["temporaryWorkspaceSize", "Temporary workspace"]].map(([key, label]) => <Field key={key} label={`${label} (quantity)`} hint={key === "temporaryWorkspaceSize" ? "Default size for temporary (emptyDir) workspaces in task agents." : undefined}><Input value={settings[key]} onChange={(event) => { setSaved(false); setSettings((current) => ({ ...current, [key]: event.target.value })); }} /></Field>)}</div>}
  </SettingsTile>;
}

// DomainTile is a pure form-convenience setting -- see
// AgentSettingsStore.GetDomain's doc comment. Saving it never touches any
// existing instance; it only changes what the create-instance dialog
// suggests for ingressHost/opencodeTerminalHost on a brand-new one.
function DomainTile() {
  const [value, setValue] = useState("");
  const [exposeByDefault, setExposeByDefault] = useState(false);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getDomainSettings()
      .then((s) => {
        setValue(s.domain || "");
        setExposeByDefault(!!s.exposeByDefault);
      })
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setDomainSettings(value, exposeByDefault);
      setValue(saved.domain || "");
      setExposeByDefault(!!saved.exposeByDefault);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Domain"
      description={
        <>
          Domain for generated public hostnames: <code>hive-&lt;id&gt;-ui.&lt;domain&gt;</code>{" "}
          for the opencode web UI, <code>hive-&lt;id&gt;-tty.&lt;domain&gt;</code> for a terminal, and likewise for
          code-server and the browser. New agents get no public hostname unless the create dialog asks for one
          ("Generate default hostname" or a typed hostname), or the switch below is on. Leaving the domain blank
          means hostnames can only be typed by hand.
        </>
      }
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="max-w-sm space-y-3">
          <Field label="Domain">
            <Input
              placeholder="apps.example.com"
              value={value}
              onChange={(e) => {
                setJustSaved(false);
                setValue(e.target.value);
              }}
            />
          </Field>
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={exposeByDefault}
              onChange={(e) => setExposeByDefault(e.target.checked)}
            />
            <span>
              Give new agents a public hostname by default
            </span>
          </label>
          <p className="text-xs text-muted-foreground">
            When enabled, new instances receive public hostnames automatically. When disabled, choose which
            surfaces get a generated hostname in the create dialog.
          </p>
        </div>
      )}
    </SettingsTile>
  );
}

// RoutingTile: fleet-wide Ingress-vs-HTTPRoute choice for every agent URL
// (main UI + code-server/browser/terminal), plus extra labels/annotations
// on every route -- see internal/instances/routing.go. Options for the
// type that isn't selected stay in local state (so flipping the toggle
// back and forth doesn't lose what was typed) but are dropped on save.
const ROUTE_TYPES = [
  { value: "httpRoute", label: "HTTPRoute (Gateway API)" },
  { value: "ingress", label: "Ingress" },
];

function RoutingTile() {
  const [type, setType] = useState("httpRoute");
  const [parentRefs, setParentRefs] = useState([]);
  const [ingressClassName, setIngressClassName] = useState("");
  const [labels, setLabels] = useState([]);
  const [annotations, setAnnotations] = useState([]);
  const [isDefault, setIsDefault] = useState(false);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  function load(s) {
    setType(s.type || "httpRoute");
    setParentRefs(
      (s.parentRefs || []).map((r) => ({ name: r.name || "", namespace: r.namespace || "", sectionName: r.sectionName || "" }))
    );
    setIngressClassName(s.ingressClassName || "");
    setLabels(s.labels || []);
    setAnnotations(s.annotations || []);
    setIsDefault(!!s.isDefault);
  }

  useEffect(() => {
    api
      .getRoutingSettings()
      .then(load)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  const dirty = (fn) => (...args) => {
    setJustSaved(false);
    fn(...args);
  };

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setRoutingSettings({
        type,
        parentRefs: type === "httpRoute" ? parentRefs : [],
        ingressClassName: type === "ingress" ? ingressClassName : "",
        labels,
        annotations,
      });
      load(saved);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Routing"
      description={
        <>
          How every agent URL is exposed -- the main UI and each capability host (code-server, browser, opencode
          terminal). Labels and annotations are added to every route AgentHive creates; for Ingress, annotations merge
          with the chart's defaults (cert-manager issuer, nginx timeouts for long-lived connections), same key
          overrides. Applies to new instances, and to existing ones on their next edit/redeploy -- switching type then
          swaps their HTTPRoutes for Ingresses (or back).
          {isDefault && " Nothing saved yet: showing the built-in defaults."}
        </>
      }
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="space-y-6">
          <div className="max-w-sm">
            <Field label="Route type">
              <Select value={type} onValueChange={dirty(setType)}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {ROUTE_TYPES.map((t) => (
                    <SelectItem key={t.value} value={t.value}>
                      {t.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>

          {type === "httpRoute" ? (
            <div className="space-y-3">
              <h4 className="text-sm font-medium">Gateway parentRefs</h4>
              {parentRefs.length === 0 && (
                <p className="text-sm text-muted-foreground">At least one Gateway is required for HTTPRoute mode.</p>
              )}
              {parentRefs.map((r, i) => (
                <div key={i} className="grid grid-cols-1 sm:grid-cols-[1fr_1fr_1fr_auto] gap-3 items-start">
                  <Field label="Gateway name">
                    <Input
                      value={r.name}
                      placeholder="my-gateway"
                      onChange={(e) =>
                        dirty(setParentRefs)((rs) => rs.map((x, idx) => (idx === i ? { ...x, name: e.target.value } : x)))
                      }
                    />
                  </Field>
                  <Field label="Namespace" hint="optional">
                    <Input
                      value={r.namespace}
                      placeholder="gateway-system"
                      onChange={(e) =>
                        dirty(setParentRefs)((rs) =>
                          rs.map((x, idx) => (idx === i ? { ...x, namespace: e.target.value } : x))
                        )
                      }
                    />
                  </Field>
                  <Field label="Section name" hint="optional">
                    <Input
                      value={r.sectionName}
                      placeholder="https"
                      onChange={(e) =>
                        dirty(setParentRefs)((rs) =>
                          rs.map((x, idx) => (idx === i ? { ...x, sectionName: e.target.value } : x))
                        )
                      }
                    />
                  </Field>
                  <Button
                    variant="ghost"
                    size="icon"
                    className="mt-6"
                    title="Remove parentRef"
                    onClick={() => dirty(setParentRefs)((rs) => rs.filter((_, idx) => idx !== i))}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </Button>
                </div>
              ))}
              <Button
                variant="secondary"
                onClick={() => dirty(setParentRefs)((rs) => [...rs, { name: "", namespace: "", sectionName: "" }])}
              >
                <Plus className="h-4 w-4" /> Add parentRef
              </Button>
            </div>
          ) : (
            <div className="max-w-sm">
              <Field label="Ingress class name" hint="blank keeps the chart default (nginx)">
                <Input value={ingressClassName} placeholder="nginx" onChange={(e) => dirty(setIngressClassName)(e.target.value)} />
              </Field>
            </div>
          )}

          <KeyValueList title="Additional labels" addLabel="Add label" rows={labels} onChange={dirty(setLabels)} />
          <KeyValueList
            title="Additional annotations"
            addLabel="Add annotation"
            rows={annotations}
            onChange={dirty(setAnnotations)}
          />
        </div>
      )}
    </SettingsTile>
  );
}

function KeyValueList({ title, addLabel, rows, onChange }) {
  return (
    <div className="space-y-3">
      <h4 className="text-sm font-medium">{title}</h4>
      {rows.length === 0 && <p className="text-sm text-muted-foreground">None.</p>}
      {rows.map((r, i) => (
        <div key={i} className="grid grid-cols-1 sm:grid-cols-[1fr_1.5fr_auto] gap-3 items-start">
          <Input
            aria-label={`${title} key ${i + 1}`}
            value={r.key}
            placeholder="key"
            onChange={(e) => onChange((rs) => rs.map((x, idx) => (idx === i ? { ...x, key: e.target.value } : x)))}
          />
          <Input
            aria-label={`${title} value ${i + 1}`}
            value={r.value}
            placeholder="value"
            onChange={(e) => onChange((rs) => rs.map((x, idx) => (idx === i ? { ...x, value: e.target.value } : x)))}
          />
          <Button
            variant="ghost"
            size="icon"
            title="Remove"
            onClick={() => onChange((rs) => rs.filter((_, idx) => idx !== i))}
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ))}
      <Button variant="secondary" onClick={() => onChange((rs) => [...rs, { key: "", value: "" }])}>
        <Plus className="h-4 w-4" /> {addLabel}
      </Button>
    </div>
  );
}

function AgentImagesTile() {
  const [rows, setRows] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getAgentDefaults()
      .then(setRows)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function updateRow(agentType, field, value) {
    setJustSaved(false);
    setRows((rs) => rs.map((r) => (r.agentType === agentType ? { ...r, [field]: value } : r)));
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      await api.setAgentDefaults(
        rows.map((r) => ({ agentType: r.agentType, repository: r.repository.trim(), tag: r.tag.trim() }))
      );
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Agent images"
      description="Default image repository/tag per agent type, used whenever the create-instance form's Image fields are left blank for that agent. Pre-defined out of the box; override here if you publish your own builds. Doesn't affect instances already created."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <Table>
          <Thead>
            <Tr>
              <Th>Agent</Th>
              <Th>Repository</Th>
              <Th>Tag</Th>
            </Tr>
          </Thead>
          <Tbody>
            {rows.map((r) => (
              <Tr key={r.agentType}>
                <Td className="font-medium whitespace-nowrap">{r.displayName}</Td>
                <Td>
                  <Input value={r.repository} onChange={(e) => updateRow(r.agentType, "repository", e.target.value)} />
                </Td>
                <Td>
                  <Input value={r.tag} onChange={(e) => updateRow(r.agentType, "tag", e.target.value)} />
                </Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
      )}
    </SettingsTile>
  );
}

// Sibling of AgentImagesTile, same per-agentType row shape, just sizing
// instead of the image -- CPU is request-only, memory gets both request
// and limit (no CPU limit field), matching the asymmetry the chart's own
// main-container `resources` block and AgentResourceDefault already have.
function AgentResourcesTile() {
  const [rows, setRows] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getAgentResourceDefaults()
      .then((items) => setRows(resourceTileRows(items)))
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function updateRow(agentType, field, value) {
    setJustSaved(false);
    setRows((rs) => rs.map((r) => (r.agentType === agentType ? { ...r, values: { ...r.values, [field]: value } } : r)));
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      await api.setAgentResourceDefaults(resourceTileSavePayload(rows));
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Agent resources"
      description="Set fleet defaults for every built-in and custom definition. New agents inherit these values; existing agents follow them after you clear their per-agent override and restart."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <Table>
          <Thead>
            <Tr>
              <Th>Agent</Th>
              <Th>CPU request</Th>
              <Th>Memory request</Th>
              <Th>CPU limit</Th>
              <Th>Memory limit</Th>
              <Th></Th>
            </Tr>
          </Thead>
          <Tbody>
            {rows.map((r) => (
              <Tr key={r.agentType}>
                <Td className="font-medium whitespace-nowrap">{r.displayName}{r.orphan && <span className="ml-2 text-xs text-muted-foreground">Deleted definition</span>}</Td>
                {RESOURCE_FIELDS.map((f) => (
                  <Td key={f.key}>
                    <Input aria-label={`${r.displayName} ${f.label}`} disabled={r.orphan} placeholder={r.placeholders[f.key]} value={r.values[f.key]} onChange={(e) => updateRow(r.agentType, f.key, e.target.value)} />
                  </Td>
                ))}
                <Td>{r.orphan && <Button variant="secondary" onClick={async () => { setError(""); try { await api.setAgentResourceDefaults([{ agentType: r.agentType, remove: true }]); setRows((current) => current.filter((item) => item.agentType !== r.agentType)); } catch (err) { setError(err.message); } }}>Remove</Button>}</Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
      )}
    </SettingsTile>
  );
}

// Rows carry a `modelsText` scratch field (the Textarea's raw, not-yet-
// split value) alongside the `models` array the API actually returns --
// same reasoning InstanceDialog.jsx's llmModels form field has for
// storing the newline-joined text instead of the array directly, just
// kept as a sibling field here since each row also needs name/baseUrl.
function LLMEndpointsTile() {
  const [endpoints, setEndpoints] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api
      .getLLMEndpoints()
      .then(setEndpoints)
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  function update(i, field, value) {
    setJustSaved(false);
    setEndpoints((rows) => rows.map((r, idx) => (idx === i ? { ...r, [field]: value } : r)));
  }

  function addRow() {
    setJustSaved(false);
    setEndpoints((rows) => [...rows, { name: "", baseUrl: "", models: [] }]);
  }

  function removeRow(i) {
    setJustSaved(false);
    setEndpoints((rows) => rows.filter((_, idx) => idx !== i));
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setLLMEndpoints(
        endpoints.map((e) => ({
          name: e.name.trim(),
          baseUrl: e.baseUrl.trim(),
          models: (e.modelsText ?? (e.models || []).join("\n"))
            .split("\n")
            .map((m) => m.trim())
            .filter(Boolean),
        }))
      );
      setEndpoints(saved);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="LLM gateway endpoints"
      description="Named LLM gateways (LiteLLM, or any OpenAI-/Anthropic-API-compatible proxy) admins pre-configure here so they show up as a dropdown in the create-instance form, instead of every admin typing a Base URL and model list by hand each time. The API key itself is never stored here -- it still reaches each instance as an attached env credential, named LLM_API_KEY for opencode and Codex, or ANTHROPIC_API_KEY for Claude."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="space-y-4">
          {endpoints.length === 0 && <p className="text-sm text-muted-foreground">No endpoints configured yet.</p>}
          {endpoints.map((e, i) => (
            <div
              key={i}
              className="grid grid-cols-1 sm:grid-cols-[1fr_1.5fr_1.5fr_auto] gap-3 items-start border-b border-border pb-4 last:border-b-0 last:pb-0"
            >
              <Field label="Name">
                <Input value={e.name} onChange={(ev) => update(i, "name", ev.target.value)} placeholder="team-proxy" />
              </Field>
              <Field label="Base URL">
                <Input
                  value={e.baseUrl}
                  onChange={(ev) => update(i, "baseUrl", ev.target.value)}
                  placeholder="https://llm-gateway.example.com/v1"
                />
              </Field>
              <Field label="Models" hint="one per line -- opencode only; Claude uses the first as ANTHROPIC_MODEL">
                <Textarea
                  rows={2}
                  value={e.modelsText ?? (e.models || []).join("\n")}
                  onChange={(ev) => update(i, "modelsText", ev.target.value)}
                  placeholder={"gpt-4o\nclaude-sonnet-5"}
                />
              </Field>
              <Button variant="ghost" size="icon" className="mt-6" onClick={() => removeRow(i)} title="Remove endpoint">
                <Trash2 className="h-3.5 w-3.5" />
              </Button>
            </div>
          ))}
          <Button variant="secondary" onClick={addRow}>
            <Plus className="h-4 w-4" /> Add endpoint
          </Button>
        </div>
      )}
    </SettingsTile>
  );
}

function NodeSchedulingTile() {
  const [allowed, setAllowed] = useState(false);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    api.getNodeSchedulingSettings()
      .then((settings) => setAllowed(settings.allowNodeScheduling === true))
      .catch((err) => setError(err.message))
      .finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setNodeSchedulingSettings(allowed);
      setAllowed(saved.allowNodeScheduling === true);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <SettingsTile
      title="Node scheduling"
      description="Control whether agents can be assigned to selected Kubernetes nodes or allowed onto tainted nodes."
      footer={<>
        <Button onClick={handleSave} disabled={saving || loading}>{saving ? "Saving…" : "Save"}</Button>
        {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
        {error && <span className="text-sm text-destructive">{error}</span>}
      </>}
    >
      {loading ? <p className="py-4 text-sm text-muted-foreground">Loading…</p> : (
        <div className="max-w-lg space-y-3">
          <label className="flex items-center gap-2 text-sm">
            <Checkbox checked={allowed} onCheckedChange={(checked) => { setJustSaved(false); setAllowed(checked === true); }} />
            Allow node selectors and tolerations on agents
          </label>
          <p className="text-xs text-muted-foreground">Turning this off makes agents with these settings show Update available. Updating an agent removes its node selector and tolerations.</p>
        </div>
      )}
    </SettingsTile>
  );
}

// UserFieldGatingTile: controls which instance fields non-admin users
// may set (issue #228). Three checkboxes, allowed runtime classes
// (multi-select from GET /api/runtime-classes), and default runtime class
// (select including "cluster default").
const CLUSTER_DEFAULT_RC = "__cluster_default__";

function UserFieldGatingTile() {
  const [allowHostnameOverrides, setAllowHostnameOverrides] = useState(false);
  const [allowBuildkit, setAllowBuildkit] = useState(false);
  const [allowK8sSandbox, setAllowK8sSandbox] = useState(false);
  const [allowedRuntimeClasses, setAllowedRuntimeClasses] = useState([]);
  const [defaultRuntimeClass, setDefaultRuntimeClass] = useState(CLUSTER_DEFAULT_RC);
  const [runtimeClasses, setRuntimeClasses] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    Promise.all([
      api.getUserFieldGatingSettings().catch(() => ({})),
      api.listRuntimeClasses().catch(() => []),
    ]).then(([settings, rcs]) => {
      setAllowHostnameOverrides(!!settings.allowHostnameOverrides);
      setAllowBuildkit(!!settings.allowBuildkit);
      setAllowK8sSandbox(!!settings.allowK8sSandbox);
      setAllowedRuntimeClasses(settings.allowedRuntimeClasses || []);
      setDefaultRuntimeClass(settings.defaultRuntimeClass || CLUSTER_DEFAULT_RC);
      setRuntimeClasses(rcs);
    })
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, []);

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const saved = await api.setUserFieldGatingSettings({
        allowHostnameOverrides,
        allowBuildkit,
        allowK8sSandbox,
        allowedRuntimeClasses,
        defaultRuntimeClass: defaultRuntimeClass === CLUSTER_DEFAULT_RC ? "" : defaultRuntimeClass,
      });
      setAllowHostnameOverrides(!!saved.allowHostnameOverrides);
      setAllowBuildkit(!!saved.allowBuildkit);
      setAllowK8sSandbox(!!saved.allowK8sSandbox);
      setAllowedRuntimeClasses(saved.allowedRuntimeClasses || []);
      setDefaultRuntimeClass(saved.defaultRuntimeClass || CLUSTER_DEFAULT_RC);
      setJustSaved(true);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  function toggleRuntimeClass(name) {
    setJustSaved(false);
    setAllowedRuntimeClasses((rcs) =>
      rcs.includes(name) ? rcs.filter((r) => r !== name) : [...rcs, name]
    );
  }

  return (
    <SettingsTile
      title="User field gating"
      description="Controls which instance fields non-admin users may set. By default all are gated: non-admins can only use cluster defaults and de-escalate (turn off buildkit or sandbox on an existing instance). In auth.mode=none everyone is admin, so gating has no effect."
      footer={
        <>
          <Button onClick={handleSave} disabled={saving || loading}>
            {saving ? "Saving…" : "Save"}
          </Button>
          {justSaved && !error && <span className="text-sm text-muted-foreground">Saved.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </>
      }
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : (
        <div className="space-y-5 max-w-lg">
          <div className="space-y-2">
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={allowHostnameOverrides} onCheckedChange={(v) => { setJustSaved(false); setAllowHostnameOverrides(v === true); }} />
              Allow hostname overrides
            </label>
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={allowBuildkit} onCheckedChange={(v) => { setJustSaved(false); setAllowBuildkit(v === true); }} />
              Allow buildkit
            </label>
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={allowK8sSandbox} onCheckedChange={(v) => { setJustSaved(false); setAllowK8sSandbox(v === true); }} />
              Allow Kubernetes sandbox
            </label>
          </div>

          <div>
            <Field label="Allowed runtime classes" hint="Runtime classes non-admins may set. Empty means only the default below is allowed.">
              <div className="space-y-1 mt-1">
                {runtimeClasses.length === 0 && (
                  <p className="text-xs text-muted-foreground">No runtime classes available on this cluster.</p>
                )}
                {runtimeClasses.map((rc) => (
                  <label key={rc.name} className="flex items-center gap-2 text-sm">
                    <Checkbox
                      checked={allowedRuntimeClasses.includes(rc.name)}
                      onCheckedChange={() => toggleRuntimeClass(rc.name)}
                    />
                    {rc.name} ({rc.handler})
                  </label>
                ))}
              </div>
            </Field>
          </div>

          <div className="max-w-sm">
            <Field label="Default runtime class" hint="Applied to new instances when runtimeClassName is not set. Applies to all callers, including admins.">
              <Select value={defaultRuntimeClass} onValueChange={(v) => { setJustSaved(false); setDefaultRuntimeClass(v); }}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={CLUSTER_DEFAULT_RC}>— cluster default —</SelectItem>
                  {runtimeClasses.map((rc) => (
                    <SelectItem key={rc.name} value={rc.name}>
                      {rc.name} ({rc.handler})
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>
        </div>
      )}
    </SettingsTile>
  );
}

// OwnersTile (issue #275): every subject that owns something, and a way to
// move all of one subject's agents, credentials, repositories and saved
// configs to another -- needed after an auth.mode switch, which gives
// every user a new subject ("local:alice" -> "jwt:<issuer>#<sub>") and
// strands what the old one owned.
const KIND_LABELS = [
  ["instances", "Agents"],
  ["credentials", "Credentials"],
  ["repositories", "Repositories"],
  ["savedConfigs", "Saved configs"],
];

function OwnersTile() {
  const [owners, setOwners] = useState([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [from, setFrom] = useState(null);

  function load() {
    setLoading(true);
    api
      .listOwners()
      .then((list) => setOwners(list || []))
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }
  useEffect(load, []);

  const targets = owners.filter((o) => o.canSignIn && o.subject !== "none:");

  return (
    <SettingsTile
      title="Owners"
      description={
        <>
          Everyone who owns agents, credentials, repositories or saved configs. Switching <code>auth.mode</code>{" "}
          gives every user a new identity, so what they owned before stays under an identity nobody can sign in
          as (marked below). Have each user sign in once, then move their old identity's objects to the new one.
        </>
      }
      footer={error ? <span className="text-sm text-destructive">{error}</span> : null}
    >
      {loading ? (
        <p className="text-sm text-muted-foreground py-4">Loading…</p>
      ) : owners.length === 0 ? (
        <p className="text-sm text-muted-foreground py-4">Nothing is owned yet.</p>
      ) : (
        <Table>
          <Thead>
            <Tr>
              <Th>Identity</Th>
              {KIND_LABELS.map(([, label]) => (
                <Th key={label} className="text-right">{label}</Th>
              ))}
              <Th />
            </Tr>
          </Thead>
          <Tbody>
            {owners.map((o) => (
              <Tr key={o.subject}>
                <Td>
                  <div className="font-medium">{o.name || o.email || ownerLabel(o.subject)}</div>
                  <div className="text-xs text-muted-foreground break-all">
                    <code>{o.subject}</code>
                    {o.email && o.name ? ` · ${o.email}` : ""}
                  </div>
                  {!o.canSignIn && o.subject !== "none:" && (
                    <div className="text-xs text-amber-600 dark:text-amber-400 mt-0.5">Can't sign in with the current auth mode</div>
                  )}
                </Td>
                {KIND_LABELS.map(([key]) => (
                  <Td key={key} className="text-right tabular-nums">{o[key] || 0}</Td>
                ))}
                <Td className="text-right">
                  <Button variant="secondary" size="sm" onClick={() => setFrom(o)}>
                    Move to…
                  </Button>
                </Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
      )}
      {from && (
        <MoveOwnerDialog
          from={from}
          targets={targets.filter((t) => t.subject !== from.subject)}
          onClose={(moved) => {
            setFrom(null);
            if (moved) load();
          }}
        />
      )}
    </SettingsTile>
  );
}

function RekeyList({ result }) {
  return (
    <ul className="text-xs space-y-1">
      {KIND_LABELS.filter(([key]) => (result[key] || []).length > 0).map(([key, label]) => (
        <li key={key}>
          <span className="font-medium">{label}:</span> {result[key].join(", ")}
        </li>
      ))}
    </ul>
  );
}

function MoveOwnerDialog({ from, targets, onClose }) {
  const [to, setTo] = useState("");
  const [preview, setPreview] = useState(null);
  const [conflicts, setConflicts] = useState(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(null);

  async function run(dryRun) {
    setError("");
    setConflicts(null);
    setBusy(true);
    try {
      const { status, body } = await api.rekeyOwner(from.subject, to.trim(), dryRun);
      if (status === 409) {
        setPreview(null);
        setConflicts(body);
      } else if (dryRun) {
        setPreview(body.moved);
      } else {
        setDone(body.moved);
      }
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  }

  const nothing = (r) => KIND_LABELS.every(([key]) => (r[key] || []).length === 0);

  return (
    <Dialog open onOpenChange={(open) => !open && onClose(!!done)}>
      <DialogContent>
        <DialogHeader title={`Move everything owned by ${from.name || ownerLabel(from.subject)}`} />
        <DialogBody>
          <p className="text-xs text-muted-foreground mb-3">
            Moves every agent, credential, repository and saved config owned by <code className="break-all">{from.subject}</code>{" "}
            to another identity. Agents keep running; nothing is restarted. Shared credentials and repositories stay shared.
          </p>
          {done ? (
            nothing(done) ? (
              <p className="text-sm">Nothing was left to move.</p>
            ) : (
              <>
                <p className="text-sm mb-2">Moved:</p>
                <RekeyList result={done} />
              </>
            )
          ) : (
            <>
              <Field label="New owner" hint="the identity's subject">
                <Input
                  list="owner-move-targets"
                  value={to}
                  placeholder="local:alice or jwt:https://issuer#sub"
                  onChange={(e) => {
                    setTo(e.target.value);
                    setPreview(null);
                    setConflicts(null);
                  }}
                />
                <datalist id="owner-move-targets">
                  {targets.map((t) => (
                    <option key={t.subject} value={t.subject}>
                      {[t.name, t.email].filter(Boolean).join(" · ") || ownerLabel(t.subject)}
                    </option>
                  ))}
                </datalist>
              </Field>
              {preview &&
                (nothing(preview) ? (
                  <p className="text-sm text-muted-foreground mt-2">Nothing to move.</p>
                ) : (
                  <div className="mt-2">
                    <p className="text-sm mb-1">Will move:</p>
                    <RekeyList result={preview} />
                  </div>
                ))}
              {conflicts && (
                <div className="mt-2 text-destructive">
                  <p className="text-sm mb-1">{conflicts.error}</p>
                  {conflicts.conflicts && <RekeyList result={conflicts.conflicts} />}
                </div>
              )}
              {error && <p className="text-sm text-destructive mt-2">{error}</p>}
            </>
          )}
        </DialogBody>
        <DialogFooter>
          {done ? (
            <Button onClick={() => onClose(true)}>Close</Button>
          ) : (
            <>
              <Button type="button" variant="secondary" onClick={() => onClose(false)}>
                Cancel
              </Button>
              <Button type="button" variant="secondary" disabled={busy || !to.trim()} onClick={() => run(true)}>
                Preview
              </Button>
              <Button type="button" disabled={busy || !preview || nothing(preview)} onClick={() => run(false)}>
                {busy ? "Moving…" : "Move"}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
