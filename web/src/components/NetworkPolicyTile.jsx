import React, { useEffect, useState } from "react";
import YAML from "yaml";
import { api } from "../lib/api";
import { SettingsTile } from "./ui/settings-tile";
import { Field } from "./ui/label";
import { Textarea } from "./ui/input";
import { Button } from "./ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./ui/select";

export function NetworkPolicyTile() {
  const [setting, setSetting] = useState({ mode: "open", ingressFrom: [] });
  const [peersText, setPeersText] = useState("[]\n");
  const [ciliumAvailable, setCiliumAvailable] = useState(false);
  const [ignored, setIgnored] = useState(false);
  const [applied, setApplied] = useState(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);

  function load(value) {
    setSetting({ mode: value.mode || "open", ingressFrom: value.ingressFrom || [] });
    setPeersText(YAML.stringify(value.ingressFrom || []));
    setCiliumAvailable(!!value.ciliumAvailable);
    setIgnored(!!value.authModeIgnoresRestriction);
  }
  useEffect(() => { api.getNetworkPolicySettings().then(load).catch((e) => setError(e.message)).finally(() => setLoading(false)); }, []);

  async function save() {
    setError(""); setApplied(null); setSaving(true);
    try {
      const peers = YAML.parse(peersText);
      if (!Array.isArray(peers)) throw new Error("ingressFrom must be a YAML or JSON list");
      const saved = await api.setNetworkPolicySettings({ mode: setting.mode, ingressFrom: peers });
      load(saved); setApplied(saved.applied);
    } catch (e) { setError(e.message); } finally { setSaving(false); }
  }

  let peersEmpty = false;
  try { const parsedPeers = YAML.parse(peersText); peersEmpty = Array.isArray(parsedPeers) && parsedPeers.length === 0; } catch { /* save reports YAML errors inline */ }

  return <SettingsTile title="Network policy" description="Choose the ingress policy applied to every agent namespace and configure trusted ingress peers."
    footer={<><Button onClick={save} disabled={loading || saving}>{saving ? "Saving…" : "Save"}</Button>{applied && <span className="text-sm text-muted-foreground">Applied to {applied.namespaces} namespaces{applied.failed?.length ? `; ${applied.failed.length} failed` : "."}</span>}{error && <span className="text-sm text-destructive">{error}</span>}</>}>
    {loading ? <p className="py-4 text-sm text-muted-foreground">Loading…</p> : <div className="max-w-2xl space-y-4">
      <Field label="Mode"><Select value={setting.mode} onValueChange={(mode) => setSetting((s) => ({ ...s, mode }))}>
        <SelectTrigger><SelectValue /></SelectTrigger><SelectContent>
          <SelectItem value="open">Open</SelectItem><SelectItem value="restricted">Restricted</SelectItem><SelectItem value="restricted-cilium" disabled={!ciliumAvailable}>Restricted with Cilium{!ciliumAvailable ? " (Cilium CRD not found)" : ""}</SelectItem>
        </SelectContent>
      </Select></Field>
      <Field label="Ingress peers (YAML or JSON)"><Textarea rows={8} value={peersText} onChange={(e) => setPeersText(e.target.value)} className="font-mono text-xs" /></Field>
      {setting.mode.startsWith("restricted") && peersEmpty && <p className="text-sm text-amber-700">Restricted mode with no peers: agents’ public hostnames will stop answering.</p>}
      {ignored && <p className="text-sm text-amber-700">auth.mode: none ignores restricted network policy settings; the effective mode is open.</p>}
      {!!applied?.failed?.length && <ul className="text-sm text-destructive">{applied.failed.map((f) => <li key={f.namespace}>{f.namespace}: {f.error}</li>)}</ul>}
    </div>}
  </SettingsTile>;
}
