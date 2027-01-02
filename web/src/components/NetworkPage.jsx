import React, { useCallback, useEffect, useMemo, useState } from "react";
import { AlertCircle, Info, Plus, Shield, ShieldCheck, CircleAlert } from "lucide-react";
import { PageHeader } from "./ui/PageHeader";
import { api } from "../lib/api";
import { Button } from "./ui/button";
import { Card } from "./ui/card";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { IngressCard } from "./network/IngressCard";
import { EgressPresetsTable } from "./network/EgressPresetsTable";
import { EgressPresetEditor } from "./network/EgressPresetEditor";
import { NetworkDiagram } from "./network/diagram/NetworkDiagram.jsx";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";
import { attachWithEdits, canReviewNetworkDraft, EMPTY_NETWORK_PEERS, networkDraftChanged, networkPreviewKey, networkReviewItems, networkSaveResultText } from "./network/networkDraft.js";

function presetName(preset) { return preset.metadata?.name || preset.name; }

export function NetworkPage({ authMode, onCreateHelper, setLeaveGuard }) {
  const [network, setNetwork] = useState(null);
  const [presets, setPresets] = useState([]);
  const [networkError, setNetworkError] = useState("");
  const [presetsError, setPresetsError] = useState("");
  const [loading, setLoading] = useState(true);
  const [editing, setEditing] = useState(null);
  const [deleteTarget, setDeleteTarget] = useState(null);
  const [deleteConflict, setDeleteConflict] = useState(null);
  const [egressDraft, setEgressDraft] = useState(null);
  const [notice, setNotice] = useState("");
  const [ingressDraft, setIngressDraft] = useState(null);
  const [attachEdits, setAttachEdits] = useState({});
  const [preview, setPreview] = useState(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState("");
  const [saveResult, setSaveResult] = useState("");
  const [previewKey, setPreviewKey] = useState("");
  const [reviewOpen, setReviewOpen] = useState(false);
  const [ingressKey, setIngressKey] = useState(0);
  const [proxyModeDraft, setProxyModeDraft] = useState(null);

  const refresh = useCallback(async () => {
    setLoading(true);
    const [networkResult, presetsResult] = await Promise.allSettled([
      api.getNetworkPolicySettings(),
      api.listEgressPresets(),
    ]);
    if (networkResult.status === "fulfilled") {
      setNetwork(networkResult.value);
      setNetworkError("");
    } else {
      setNetworkError(networkResult.reason.message);
    }
    if (presetsResult.status === "fulfilled") {
      const nextPresets = Array.isArray(presetsResult.value) ? presetsResult.value : [];
      setPresets(nextPresets);
      setPresetsError("");
    } else {
      setPresets([]);
      setPresetsError(
        presetsResult.reason.status === 404
          ? "Egress presets are not available on this AgentHive version."
          : presetsResult.reason.message,
      );
    }
    setLoading(false);
  }, []);
  useEffect(() => { refresh(); }, [refresh]);
  const draftMode = ingressDraft?.mode || network?.mode || "open";
  const draftPeers = ingressDraft?.ingressFrom || network?.ingressFrom || EMPTY_NETWORK_PEERS;
  const draftEgress = egressDraft || network?.agentEgress || "open";
  const proxyMode = network?.egressProxyMode || "off";
  const draftProxyMode = proxyModeDraft || proxyMode;
  const attachDraft = useMemo(() => attachWithEdits(presets, attachEdits, presetName), [presets, attachEdits]);
  const draft = { mode: draftMode, ingressFrom: draftPeers, agentEgress: draftEgress, attach: attachDraft, egressProxyMode: draftProxyMode };
  const changed = !!ingressDraft?.invalid || networkDraftChanged(network, draft, presets, presetName);
  const discard = () => { setIngressDraft(null); setEgressDraft(null); setAttachEdits({}); setProxyModeDraft(null); setSaveResult(""); setIngressKey((key) => key + 1); };
  useEffect(() => {
    if (!changed) return undefined;
    const warn = (event) => { event.preventDefault(); event.returnValue = ""; };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [changed]);
  useEffect(() => {
    if (!setLeaveGuard) return undefined;
    setLeaveGuard(changed ? () => () => window.confirm("Discard your unsaved changes?") : null);
    return () => setLeaveGuard(null);
  }, [changed, setLeaveGuard]);
  useEffect(() => {
    if (!network || loading) return undefined;
    if (ingressDraft?.invalid) { setPreviewLoading(false); setPreviewError("Fix the ingress peer YAML to preview these changes."); return undefined; }
    let active = true;
    const request = { mode: draftMode, ingressFrom: draftPeers, agentEgress: draftEgress, egressProxyMode: draftProxyMode };
    if (Object.keys(attachDraft).length) request.attach = attachDraft;
    const requestKey = networkPreviewKey(request);
    setPreviewLoading(true);
    const timer = setTimeout(() => {
      api.previewNetworkPolicySettings(request)
        .then((result) => { if (active) { setPreview(result); setPreviewKey(requestKey); setPreviewError(""); } })
        .catch((error) => { if (active) setPreviewError(error.message); })
        .finally(() => { if (active) setPreviewLoading(false); });
    }, 300);
    return () => { active = false; clearTimeout(timer); };
  }, [network, loading, draftMode, draftEgress, draftPeers, attachDraft, ingressDraft?.invalid]);
  const currentPreviewKey = networkPreviewKey({ mode: draftMode, ingressFrom: draftPeers, agentEgress: draftEgress, attach: attachDraft, egressProxyMode: draftProxyMode });
  const previewCurrent = previewKey === currentPreviewKey;
  const canReview = canReviewNetworkDraft({ changed, previewCurrent, previewLoading, previewError, invalid: ingressDraft?.invalid });

  async function saveAll() {
    setReviewOpen(false);
    setSaveResult("");
    try {
      const result = await api.saveNetworkSettings(draft);
      const parts = result.parts || {};
      if (parts.network?.status === "saved") {
        setIngressDraft(null);
        setEgressDraft(null);
        setIngressKey((key) => key + 1);
      }
      setAttachEdits((edits) => Object.fromEntries(Object.entries(edits).filter(([name]) => parts[`attach:${name}`]?.status !== "saved")));
      const problems = networkSaveResultText(parts);
      const failedAgents = result.appliedFailures?.length || 0;
      setSaveResult([problems && `Not everything was saved. ${problems}.`, failedAgents && `Saved, but the rules couldn’t be applied in ${failedAgents} namespaces. AgentHive keeps retrying.`].filter(Boolean).join(" "));
      setNotice(problems ? "" : "Network settings saved.");
      await refresh();
    } catch (error) { setSaveResult(`Nothing was saved. ${error.message}`); }
  }

  async function savePreset(oldName, payload) {
    const saved = oldName
      ? await api.updateEgressPreset(oldName, payload)
      : await api.createEgressPreset(payload);
    setNotice("Preset saved.");
    await refresh();
    return saved;
  }

  async function deletePreset() {
    try {
      await api.deleteEgressPreset(presetName(deleteTarget));
      setDeleteTarget(null);
      setDeleteConflict(null);
      setNotice("Preset deleted.");
      await refresh();
    } catch (error) {
      if (error.status === 409) {
        const agents = error.body?.agents || error.body?.references || [];
        setDeleteConflict({ preset: deleteTarget, agents });
        setDeleteTarget(null);
        return;
      }
      throw error;
    }
  }

  async function resetPreset(preset) {
    const name = presetName(preset);
    try {
      const saved = await api.resetEgressPreset(name);
      setNotice("Built-in preset reset.");
      await refresh();
      return saved;
    } catch (e) {
      setNotice(e.message || "Preset reset is not available.");
    }
  }

  const sortedPresets = useMemo(
    () =>
      [...presets].sort((a, b) =>
        (a.spec?.displayName || presetName(a)).localeCompare(
          b.spec?.displayName || presetName(b),
        ),
      ),
    [presets],
  );

  const presetNames = Object.fromEntries(presets.map((preset) => [presetName(preset), preset.spec?.displayName || presetName(preset)]));

  if (editing) {
    return (
      <div className="space-y-4">
        <EgressPresetEditor preset={editing === "new" ? null : editing} onCancel={() => setEditing(null)} onSave={savePreset} onCreateHelper={onCreateHelper} ciliumAvailable={!!network?.ciliumAvailable} />
      </div>
    );
  }

  const egressAvailable =
    network && Object.prototype.hasOwnProperty.call(network, "agentEgress");
  const egressMode = network?.agentEgress || "open";
  const missingNetworkVersion = !!network && !egressAvailable;
  const presetsUnavailable = presetsError.includes(
    "not available on this AgentHive version",
  );

  return (
    <div className="space-y-6">
      <PageHeader title="Network" subtitle="Manage ingress, agent egress, and reusable egress presets." actions={<AskHelperControl isAdmin onCreateHelper={onCreateHelper} placeID="network/page" conversationKey="network-page" values={{
        ingressMode: network?.mode || "",
        ingressPeerCount: network?.ingressFrom?.length || 0,
        egressMode,
        ciliumFound: !!network?.ciliumAvailable,
        signInOff: authMode === "none",
        presets: presets.map((preset) => `${presetName(preset)} (${(preset.spec || preset).attach || "optional"})`).join(", "),
        message: networkError || presetsError,
      }} />} />

      {notice && (
        <div
          role="status"
          className="rounded-md border border-border bg-muted/40 px-4 py-3 text-sm"
        >
          {notice}
          <button
            className="float-right text-muted-foreground"
            onClick={() => setNotice("")}
          >
            Dismiss
          </button>
        </div>
      )}

      {networkError && (
        <div
          role="alert"
          className="rounded-md border border-destructive/30 bg-destructive/5 px-4 py-3 text-sm text-destructive"
        >
          {networkError}
        </div>
      )}

      {preview?.diagram && <NetworkDiagram diagram={preview.diagram} savedDiagram={preview.savedDiagram} subject="New agents" centerLabel="A new agent" centerSubtitle="with your Required and Default presets" ciliumAvailable={network?.ciliumAvailable} preview={changed} status={changed ? "Preview, not saved" : "Saved settings"} loading={previewLoading} error={previewError} presetNames={presetNames} />}
      {!preview?.diagram && previewError && <p role="alert" className="text-sm text-destructive">{previewError}</p>}
      <div className="flex flex-wrap items-center justify-between gap-3 text-sm">
        <span className="min-w-0 flex-1 basis-64 text-muted-foreground">{changed ? "The diagram shows your unsaved changes. Agents aren’t affected until you save." : "Change a setting below to preview it here first."}</span>
        <div className="flex gap-2"><Button variant="secondary" disabled={!changed} onClick={discard}>Discard</Button><Button disabled={!canReview} onClick={() => setReviewOpen(true)}>Review and save</Button></div>
      </div>
      {saveResult && <p role="alert" className="rounded-md border border-amber-500/40 bg-amber-500/5 px-4 py-3 text-sm">{saveResult}</p>}
      <div className="grid gap-4 lg:grid-cols-2">
      <IngressCard key={ingressKey} managedDraft onDraftChange={(value) => { setSaveResult(""); setIngressDraft(value); }} />

      <Card className="overflow-hidden">
        <div className="flex flex-wrap items-start justify-between gap-4 border-b border-border px-5 py-4">
          <div>
            <h3 className="text-sm font-semibold">Agent egress</h3>
            <p className="mt-1 text-xs text-muted-foreground">
              Where agents may connect to. Applies to every agent’s namespace, its sandbox and its build namespace.
            </p>
          </div>
        </div>
        <div className="px-5 py-4">
          <div
            className="inline-flex rounded-md border border-border p-1"
            role="group"
            aria-label="Agent egress mode"
          >
            {["open", "restricted"].map((mode) => (
              <Button
                key={mode}
                size="sm"
                variant={(egressDraft || egressMode) === mode ? "default" : "ghost"}
                disabled={!egressAvailable || loading}
                onClick={() => { setSaveResult(""); setEgressDraft(mode); }}
              >
                {mode === "open" ? (
                  <Shield className="h-4 w-4" />
                ) : (
                  <ShieldCheck className="h-4 w-4" />
                )}
                {mode === "open" ? "Open" : "Restricted"}
              </Button>
            ))}
          </div>
        <div className="mt-3 text-xs text-muted-foreground">
          {(egressDraft || egressMode) === "open" ? "Agents can connect anywhere their cluster network allows. Presets below are kept but not applied, and owners don’t see the preset picker." : "Agents can connect only to internal services and destinations allowed by their presets."}
        </div>
        <div className="mt-4 space-y-2 text-xs text-muted-foreground">
          {loading ? (
            <span className="text-muted-foreground">
              Loading network settings…
            </span>
          ) : missingNetworkVersion ? (
            <span className="text-muted-foreground">
              Not available on this AgentHive version.
            </span>
          ) : (
            <span className="text-muted-foreground">
              <span
                className={`mr-2 inline-block h-2 w-2 rounded-full ${
                  network.ciliumAvailable
                    ? "bg-emerald-500"
                    : "bg-muted-foreground"
                }`}
              />
              {network.ciliumAvailable ? "Cilium detected: host-name rules available." : "Cilium not detected: host-name rules unavailable."}
            </span>
          )}
          <p className="mt-2">Applies under every sign-in mode, including <code>auth.mode: none</code>.</p>
        </div>
        </div>
      </Card>
      </div>

      {/* Egress proxy card */}
      {network?.egressProxy && (
        <EgressProxyCard
          proxy={network.egressProxy}
          mode={proxyMode}
          draftMode={draftProxyMode}
          onModeChange={(mode) => { setSaveResult(""); setProxyModeDraft(mode); }}
          loading={loading}
          agents={network.egressProxyAgents}
          presets={sortedPresets}
        />
      )}

      <section className="space-y-3">
        <div className="flex items-center justify-between gap-3">
          <div>
            <h3 className="text-sm font-semibold">Egress presets ({sortedPresets.length} presets)</h3>
            <p className="mt-1 text-xs text-muted-foreground">
              Required presets apply to every agent; new agents start with the Default presets, and owners can remove them; Optional presets are chosen by owners. Switching egress to Restricted adds the Default presets to agents that have none.
              {draftProxyMode && draftProxyMode !== "off" ? " For an agent on the proxy, a preset is an exception that goes around it." : ""}
            </p>
          </div>
          <Button
            onClick={() => setEditing("new")}
            disabled={!!presetsError}
          >
            <Plus className="h-4 w-4" /> New preset
          </Button>
        </div>
        {loading ? (
          <p className="py-6 text-sm text-muted-foreground">
            Loading presets…
          </p>
        ) : presetsError ? (
          <div className="rounded-lg border border-border p-5 text-sm text-muted-foreground">
            <CircleAlert className="mr-2 inline h-4 w-4" />
            {presetsError}
          </div>
        ) : (
          <EgressPresetsTable
            presets={sortedPresets}
            onEdit={setEditing}
            onDelete={setDeleteTarget}
            onReset={resetPreset}
            attachDraft={attachDraft}
            onAttachChange={(name, mode) => { setSaveResult(""); setAttachEdits((current) => ({ ...current, [name]: mode })); }}
            proxyMode={draftProxyMode}
          />
        )}
      </section>

      <ConfirmDialog
        open={reviewOpen}
        onOpenChange={setReviewOpen}
        title="Save network settings?"
        description={network && <NetworkReview items={networkReviewItems({ network, draft, presets, nameOf: presetName })} preview={preview} restricting={draftEgress === "restricted" && egressMode !== "restricted"} proxyChanges={preview?.egressProxyChanges} presetNames={presetNames} />}
        confirmLabel="Save"
        confirmDisabled={!canReview}
        destructive={false}
        onConfirm={saveAll}
      />

      <ConfirmDialog
        open={!!deleteTarget}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={`Delete ${deleteTarget ? presetName(deleteTarget) : "preset"}?`}
        description="This preset will no longer be available for agents to select."
        confirmLabel="Delete preset"
        onConfirm={deletePreset}
      />

      <ConfirmDialog
        open={!!deleteConflict}
        onOpenChange={(open) => !open && setDeleteConflict(null)}
        title="Preset is in use"
        description={
          <span>
            This preset is attached to:{" "}
            {deleteConflict?.agents?.length
              ? deleteConflict.agents.join(", ")
              : "one or more agents"}
            . Remove it from those agents before deleting.
          </span>
        }
        confirmLabel="Close"
        hideCancel
        destructive={false}
        onConfirm={async () => setDeleteConflict(null)}
      />
    </div>
  );
}

// Egress proxy card component — shown only when the API returns egressProxy data.
function EgressProxyCard({ proxy, mode, draftMode, onModeChange, loading, agents, presets }) {
  const isInstalled = proxy?.installed;
  const isRunning = proxy?.readyPods > 0 && proxy?.desiredPods > 0;
  const active = draftMode || mode;
  const MODES = [
    ["off", "Off"],
    ["optional", "Optional"],
    ["default", "Default"],
    ["required", "Required"],
  ];
  const MODE_TEXT = {
    off: "No agent uses the proxy.",
    optional: "Owners can turn the proxy on for an agent. New agents start without it.",
    default: "New agents start with the proxy on, and without presets that open the internet directly. Owners can change both.",
    required: "Every agent uses the proxy. Presets that open the internet directly can’t be used.",
  };
  const using = agents?.using || 0;
  const total = agents?.total || 0;
  const pending = agents?.pending || [];

  if (!isInstalled) {
    return (
      <Card className="mt-4">
        <div className="px-5 py-4">
          <h3 className="text-sm font-semibold">Egress proxy</h3>
          <p className="mt-1 text-xs text-muted-foreground">
            One way out for web traffic and Git. Agents on the proxy can’t connect to the internet directly, with egress Open or Restricted.
          </p>
          <div className="mt-3 text-xs text-muted-foreground">The proxy isn’t installed.</div>
          <div className="mt-3 flex items-start gap-2.5 rounded-md border border-sky-500/30 bg-sky-500/10 px-3 py-2.5 text-xs text-sky-300">
            <Info className="mt-0.5 h-4 w-4 shrink-0" />
            <p>To install it, set <code className="rounded bg-muted px-1 py-0.5">egressProxy.enabled</code> in AgentHive's Helm values. Installing it changes nothing for agents until you choose a mode here.</p>
          </div>
        </div>
      </Card>
    );
  }

  return (
    <Card className="mt-4">
      <div className="px-5 py-4">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div>
            <h3 className="text-sm font-semibold">Egress proxy</h3>
            <p className="mt-1 text-xs text-muted-foreground">
              One way out for web traffic and Git. Agents on the proxy can’t connect to the internet directly, with egress Open or Restricted.
            </p>
          </div>
        </div>
        <div className="mt-3 inline-flex rounded-md border border-border p-1" role="group" aria-label="Egress proxy mode">
          {MODES.map(([m, label]) => (
            <button
              key={m}
              type="button"
              className={`rounded px-3 py-1.5 text-xs font-medium transition ${active === m ? "bg-amber-500 text-black font-semibold" : "text-muted-foreground hover:bg-muted"}`}
              disabled={loading}
              onClick={() => onModeChange(m)}
            >
              {label}
            </button>
          ))}
        </div>
        <div className="mt-3 text-xs text-muted-foreground">{MODE_TEXT[active] || MODE_TEXT.off}</div>
        {active !== "off" && (
          <div className="mt-2 flex items-center gap-2 text-xs">
            <span className={`inline-block h-2 w-2 rounded-full ${isRunning ? "bg-emerald-500" : "bg-orange-500"}`} />
            {isRunning
              ? `Running, ${proxy.readyPods} of ${proxy.desiredPods} pods. ${total > 0 ? `${using} of ${total} agents use it.` : "No agent uses it."}`
              : "Not running, 0 of 2 pods"}
          </div>
        )}
        {!isRunning && active !== "off" && (
          <div className="mt-3 flex items-start gap-2.5 rounded-md border border-orange-500/40 bg-orange-500/5 px-3 py-2.5 text-xs text-orange-300">
            <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
            <p>
              <strong>{using} agents have no internet access.</strong> That usually includes their model. They reconnect when the proxy runs again.
            </p>
          </div>
        )}
        {pending.length > 0 && (
          <div className="mt-2 flex items-start gap-2.5 rounded-md border border-orange-500/40 bg-orange-500/5 px-3 py-2.5 text-xs text-orange-300">
            <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
            <p>
              <strong>{pending.length} agent{pending.length === 1 ? "" : "s"} don't use the proxy yet.</strong>{" "}
              They keep their current access until they restart: {pending.slice(0, 5).map((a) => a.name).join(", ")}{pending.length > 5 ? ` and ${pending.length - 5} more` : ""}.
            </p>
          </div>
        )}
        {active !== "off" && isInstalled && (
          <div className="mt-3 flex items-start gap-2.5 rounded-md border border-sky-500/30 bg-sky-500/10 px-3 py-2.5 text-xs text-sky-300">
            <Info className="mt-0.5 h-4 w-4 shrink-0" />
            <p>The proxy allows <strong>any public host</strong> and logs it. It refuses private addresses, but it doesn’t stop an agent from sending data out.</p>
          </div>
        )}
      </div>
    </Card>
  );
}

function NetworkReview({ items, preview, restricting, proxyChanges, presetNames }) {
  const agents = preview?.changedAgents || [];
  const added = preview?.defaultPresetsAdded || [];
  return (
    <div className="space-y-3 text-sm">
      <ul className="list-inside list-disc space-y-1 text-foreground">{items.map((item) => <li key={item}>{item}</li>)}</ul>
      <p>{agents.length ? `Affects ${agents.length} ${agents.length === 1 ? "agent" : "agents"}: ${agents.slice(0, 10).map((agent) => agent.name).join(", ")}${agents.length > 10 ? ` and ${agents.length - 10} more` : ""}.` : "No existing agent is affected."}</p>
      {added.length > 0 && <p>Agents without presets get {added.map((name) => presetNames[name] || name).join(", ")}.</p>}
      {proxyChanges && <div className="space-y-2">
        {proxyChanges.switchOn?.length > 0 && <p><strong>{proxyChanges.switchOn.length} agents</strong> will use the proxy: each one switches at its next restart. Until then it keeps its current access.</p>}
        {proxyChanges.switchOff?.length > 0 && <p><strong>{proxyChanges.switchOff.length} agents</strong> stop using the proxy at their next restart.</p>}
        {proxyChanges.presetsNotApplied?.length > 0 && <p>Presets that stop applying: {proxyChanges.presetsNotApplied.map((p) => `"${p.preset}" for ${p.agents} agent${p.agents === 1 ? "" : "s"}`).join(", ")}.</p>}
        {proxyChanges.modelUnreachable?.length > 0 && <div className="flex items-start gap-2.5 rounded-md border border-orange-500/40 bg-orange-500/5 p-3 text-xs text-orange-300">
          <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
          <p><strong>{proxyChanges.modelUnreachable.length} agents may lose their model.</strong>{" "}
            {proxyChanges.modelUnreachable.map((a) => a.name).join(", ")} use{" "}
            <code>{proxyChanges.modelUnreachable[0].url}</code>, a private address that the proxy refuses.{" "}
            {proxyChanges.modelUnreachable[0]?.needsNoProxy
              ? "Add the name to Skip the proxy for, or add a preset that opens it."
              : "Add a preset that opens it."} before you restart them.
          </p>
        </div>}
        {proxyChanges.noInternet?.length > 0 && <div className="flex items-start gap-2.5 rounded-md border border-orange-500/40 bg-orange-500/5 p-3 text-xs text-orange-300">
          <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
          <p>
            <strong>{proxyChanges.noInternet.length} agent{proxyChanges.noInternet.length === 1 ? "" : "s"} will have no internet access.</strong>{" "}
            {proxyChanges.noInternet.map((a) => a.name).join(", ")} have no preset that opens the internet. Add one before you restart them.
          </p>
        </div>}
      </div>}
      {restricting && <div className="space-y-2 rounded-md border border-amber-500/40 bg-amber-500/5 p-3">
        <p>With Cilium, open connections that the new rules don't allow are cut within seconds. With other network plugins, they may continue until they close.</p>
        <p>Agents installed from npm need a route to the package registry when they start. An admin can avoid that with an agent image from the <a className="underline" href="/images">Images page</a>.</p>
      </div>}
      {preview?.warnings?.length > 0 && <ul className="space-y-1 text-amber-500">{preview.warnings.map((warning, index) => <li key={index}>{warning.agent?.name}: {warning.reason}</li>)}</ul>}
    </div>
  );
}
