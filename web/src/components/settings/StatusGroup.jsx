import React, { useEffect, useState } from "react";
import { Button } from "../ui/button";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { api } from "../../lib/api";
import { DOCS } from "../../lib/docsLinks";
import { SettingCard, CardBody, StatusBadge } from "./SettingCard";

export function StatusGroup({ chatStatus }) {
  return <>
    <InternalTLSCard />
    <AgentMetricsCard />
    <ChatStatusCard chatStatus={chatStatus} />
  </>;
}

// usePolled loads a status every 30 s while the card is shown.
function usePolled(fetcher) {
  const [status, setStatus] = useState(null);
  const [error, setError] = useState("");
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let active = true;
    const load = () => fetcher().then((v) => { if (active) { setStatus(v); setError(""); } }).catch((e) => { if (active) setError(e.message); });
    load();
    const timer = setInterval(load, 30000);
    return () => { active = false; clearInterval(timer); };
  }, [tick]); // eslint-disable-line
  return { status, error, reload: () => setTick((t) => t + 1) };
}

const Row = ({ label, children, className }) => <><dt className="text-muted-foreground">{label}</dt><dd className={className}>{children}</dd></>;

function InternalTLSCard() {
  const { status, error: loadError, reload } = usePolled(api.getInternalTLSStatus);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState(null); // "rotate" | "retire"
  const [busy, setBusy] = useState(false);
  const builtIn = status?.activeSource === "builtin" || status?.mode === "built-in";
  const unavailableReason = status?.rotationUnavailableReason === "cert_manager" ? "cert-manager manages this certificate." : status?.rotationUnavailableReason === "switch_in_progress" ? "A CA switch is in progress." : "";
  const date = (value) => (value ? new Date(value).toLocaleString() : "—");
  async function run() {
    setBusy(true);
    setError("");
    try {
      if (confirm === "rotate") await api.rotateInternalTLSCA();
      else await api.retireInternalTLSCA();
      setConfirm(null);
      reload();
    } catch (err) { setError(err.message); } finally { setBusy(false); }
  }
  const badge = status ? <StatusBadge tone={status.ready ? (status.switchInProgress ? "warn" : "ok") : "warn"}>{status.ready ? (status.switchInProgress ? "Rotating" : "Ready") : "Not ready"}</StatusBadge> : null;
  return <SettingCard id="internal-tls" title="Internal TLS" badge={badge} help="Certificate of AgentHive's in-cluster HTTPS endpoint, and where a CA switch stands.">
    <CardBody>
      {!status && !loadError ? <p className="text-sm text-muted-foreground">Loading…</p> : !status ? <p className="text-sm text-destructive">{loadError}</p> : <>
        <dl className="grid max-w-3xl grid-cols-[minmax(140px,180px)_1fr] gap-x-6 gap-y-2 text-sm">
          <Row label="Mode">{status.mode}</Row>
          <Row label="Status">{status.reason || "Certificate source is ready"}</Row>
          <Row label="Transition">{status.phase}{status.switchInProgress ? " · CA rotation in progress" : ""}</Row>
          <Row label="Serving source">{status.activeSource} ({status.activeSecret})</Row>
          <Row label="CA fingerprints" className="break-all">{status.oldCAFingerprint || "—"} / {status.newCAFingerprint || status.activeCAFingerprint || "—"}</Row>
          <Row label="Published">{date(status.publishedAt)}</Row>
          <Row label="Retire old CA">{date(status.retireAt)}</Row>
          {builtIn && <><Row label="CA expires">{date(status.caExpiresAt)}</Row><Row label="Automatic rotation">{date(status.automaticRotationAt)}</Row></>}
        </dl>
        <div className="mt-4 flex flex-wrap items-center gap-3">
          <Button size="sm" variant="secondary" onClick={() => setConfirm("rotate")} disabled={!status.rotationAvailable || busy}>Rotate CA…</Button>
          {status.retireAvailable && <Button size="sm" variant="secondary" onClick={() => setConfirm("retire")} disabled={busy}>Retire old CA now…</Button>}
          {!status.rotationAvailable && unavailableReason && <span className="text-sm text-muted-foreground">{unavailableReason}</span>}
          {error && <span role="alert" className="text-sm text-destructive">{error}</span>}
        </div>
      </>}
    </CardBody>
    <Dialog open={!!confirm} onOpenChange={(open) => !open && setConfirm(null)}>
      <DialogContent>
        <DialogHeader title={confirm === "retire" ? "Retire the old CA now?" : "Rotate the in-cluster CA?"} />
        <DialogBody><p className="text-sm text-muted-foreground">{confirm === "retire"
          ? "The old CA is removed from every agent's trust bundle immediately. Programs that haven't re-read the CA file since the switch will fail TLS to AgentHive until they reload it."
          : "AgentHive creates a new CA and serves a certificate from it once every agent namespace has it. Agents trust both CAs until 24 hours after the switch. A long-running program that loaded the CA file before the rotation fails once the new certificate is served, and needs a restart."}</p></DialogBody>
        <DialogFooter><Button variant="secondary" onClick={() => setConfirm(null)}>Cancel</Button><Button onClick={run} disabled={busy}>{busy ? (confirm === "retire" ? "Retiring…" : "Rotating…") : confirm === "retire" ? "Retire old CA now" : "Rotate CA"}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </SettingCard>;
}

const fmtBytes = (n) => { if (!n) return "0 B"; const units = ["B", "KiB", "MiB", "GiB", "TiB"]; const i = Math.min(units.length - 1, Math.floor(Math.log(n) / Math.log(1024))); return `${(n / 1024 ** i).toFixed(i > 1 ? 1 : 0)} ${units[i]}`; };
const time = (value) => (value ? new Date(value).toLocaleTimeString() : "—");

function AgentMetricsCard() {
  const { status, error } = usePolled(api.getMetricsStatus);
  const used = status?.storage?.usedBytes || 0, size = status?.storage?.sizeBytes || 0;
  const pct = size ? Math.min(100, (used / size) * 100) : 0;
  const unavailable = status?.enabled && status?.available === false;
  const badge = status ? <StatusBadge tone={!status.enabled ? "off" : unavailable ? "warn" : "ok"}>{!status.enabled ? "Off" : unavailable ? "Not collecting" : "Collecting"}</StatusBadge> : null;
  return <SettingCard id="agent-metrics" title="Agent metrics" badge={badge} help={<>CPU and memory history for every agent, from the cluster's metrics-server, shown on each agent's Metrics tab. Set in the agenthive chart (<code>metrics.*</code>). <a href={DOCS.settingsPage} target="_blank" rel="noopener" className="text-accent hover:underline">Learn more</a></>}>
    <CardBody>
      {!status && !error ? <p className="text-sm text-muted-foreground">Loading…</p> : error ? <p className="text-sm text-destructive">{error}</p> : <dl className="grid max-w-3xl grid-cols-[minmax(140px,180px)_1fr] gap-x-6 gap-y-2 text-sm">
        {!status.enabled ? <Row label="To turn on">Set <code>metrics.enabled: true</code> in the agenthive chart and upgrade.</Row> : <>
          {unavailable && <><Row label="Not collecting since" className="text-amber-400">{time(status.lastCollection?.at)}</Row><Row label="Reason" className="break-all font-mono text-[11px]">{status.reason}</Row></>}
          <Row label="Source">{status.source} · every {status.interval} · kept {status.retention}</Row>
          <Row label="Last collection">{status.lastCollection ? `${time(status.lastCollection.at)} · ${status.lastCollection.agents} agents, ${status.lastCollection.containers} containers · took ${(status.lastCollection.durationMs / 1000).toFixed(1)} s` : "Waiting for the first collection"}</Row>
          <Row label="Last cleanup">{status.lastCleanup ? `${time(status.lastCleanup.at)} · removed the history of ${status.lastCleanup.removedAgents} deleted agent${status.lastCleanup.removedAgents === 1 ? "" : "s"}` : "—"}</Row>
          <Row label="Backing filesystem"><div className="flex max-w-md items-center gap-3"><div className="h-2 flex-1 overflow-hidden rounded bg-muted"><div className={`h-full ${pct > 80 ? "bg-amber-400" : "bg-purple-400"}`} style={{ width: `${pct}%` }} /></div><span className="whitespace-nowrap">{fmtBytes(used)} of {fmtBytes(size)} used</span></div></Row>
        </>}
      </dl>}
    </CardBody>
  </SettingCard>;
}

function ChatStatusCard({ chatStatus }) {
  const enabled = chatStatus?.enabled;
  const available = chatStatus?.available;
  const badge = enabled
    ? <StatusBadge tone={available ? "ok" : "warn"}>{available ? "On" : "Unavailable"}</StatusBadge>
    : <StatusBadge tone="off">Off</StatusBadge>;
  return <SettingCard id="chat-status" title="Chat service" badge={badge} help="The chat service lets agents ask their owner questions. Set in the agenthive chart (chat.enabled).">
    <CardBody>
      {!enabled ? <p className="text-sm text-muted-foreground">Chat is turned off. An administrator enables it with <code>chat.enabled</code> in the Helm chart.</p> : <>
        <dl className="grid max-w-3xl grid-cols-[minmax(140px,180px)_1fr] gap-x-6 gap-y-2 text-sm">
          <Row label="Status">{available ? "Running" : "Unavailable"}</Row>
          {!available && <Row label="Reason">{chatStatus?.reason || "—"}</Row>}
          <Row label="Open questions">{chatStatus?.openQuestions || 0}</Row>
        </dl>
      </>}
    </CardBody>
  </SettingCard>;
}
