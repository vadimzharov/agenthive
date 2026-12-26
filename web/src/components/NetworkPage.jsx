import React, { useCallback, useEffect, useMemo, useState } from "react";
import { PageHeader } from "./ui/PageHeader";
import { Plus, Shield, ShieldCheck, CircleAlert } from "lucide-react";
import { api } from "../lib/api";
import { Button } from "./ui/button";
import { Card } from "./ui/card";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { IngressCard } from "./network/IngressCard";
import { EgressPresetsTable } from "./network/EgressPresetsTable";
import { EgressPresetEditor } from "./network/EgressPresetEditor";
import { NetworkDiagram } from "./network/diagram/NetworkDiagram.jsx";
import { EMPTY_NETWORK_PEERS, canReviewNetworkDraft, mergeAttachDraft, networkDraftChanged, networkPreviewKey, networkSaveResultText } from "./network/networkDraft.js";

function presetName(preset) { return preset.metadata?.name || preset.name; }

export function NetworkPage({ setLeaveGuard }) {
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
  const [attachDraft, setAttachDraft] = useState({});
  const [preview, setPreview] = useState(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState("");
  const [saveResult, setSaveResult] = useState("");
  const [previewKey, setPreviewKey] = useState("");
  const [reviewOpen, setReviewOpen] = useState(false);
  const [ingressKey, setIngressKey] = useState(0);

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
      setAttachDraft((current) => mergeAttachDraft(nextPresets, current, presetName));
      setPresetsError("");
    } else {
      setPresets([]);
      setAttachDraft({});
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
  const changed = networkDraftChanged(network, { mode: draftMode, ingressFrom: draftPeers, agentEgress: draftEgress, attach: attachDraft }, presets, presetName);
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
    const request = { mode: draftMode, ingressFrom: draftPeers, agentEgress: draftEgress };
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
  const currentPreviewKey = networkPreviewKey({ mode: draftMode, ingressFrom: draftPeers, agentEgress: draftEgress, attach: attachDraft });
  const previewCurrent = previewKey === currentPreviewKey;
  const canReview = canReviewNetworkDraft({ changed, previewCurrent, previewLoading, previewError, invalid: ingressDraft?.invalid });

  async function saveAll() {
    setReviewOpen(false);
    setSaveResult("");
    try {
      const result = await api.saveNetworkSettings({ mode: draftMode, ingressFrom: draftPeers, agentEgress: draftEgress, attach: attachDraft });
      const failed = Object.entries(result.parts || {}).filter(([, part]) => part.status !== "saved");
      setSaveResult(networkSaveResultText(result.parts));
      setNotice(failed.length ? `Some network settings were not saved: ${failed.map(([name]) => name).join(", ")}.` : "Network settings saved.");
      const attachSaved = result.parts?.attach?.status === "saved";
      const networkSaved = result.parts?.network?.status === "saved";
      const pendingAttach = attachDraft;
      await refresh();
      if (!attachSaved) setAttachDraft(pendingAttach);
      if (networkSaved) {
        setIngressDraft(null);
        setEgressDraft(null);
        setIngressKey((key) => key + 1);
      }
      if (!failed.length) {
        setIngressDraft(null);
        setEgressDraft(null);
        setIngressKey((key) => key + 1);
      }
    } catch (error) { setPreviewError(error.message); }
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

  if (editing) {
    return (
      <EgressPresetEditor
        preset={editing === "new" ? null : editing}
        onCancel={() => setEditing(null)}
        onSave={savePreset}
        ciliumAvailable={!!network?.ciliumAvailable}
      />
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
      <PageHeader title="Network" subtitle="Manage ingress, agent egress, and reusable egress presets." />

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

      {(preview?.diagram || preview?.savedDiagram) && <NetworkDiagram diagram={preview?.diagram || preview?.savedDiagram} savedDiagram={preview?.savedDiagram} subject="New agents" centerLabel="A new agent" centerSubtitle="with Required and Default presets" ciliumAvailable={network?.ciliumAvailable} status={changed ? "Preview, not saved" : "Saved settings"} loading={previewLoading} error={previewError} title={preview?.summary} />}
      {!preview?.diagram && previewError && <p role="alert" className="text-sm text-destructive">{previewError}</p>}
      {saveResult && <p role="status" className="text-sm text-amber-500">{saveResult}</p>}
      <div className="flex items-center justify-between gap-3 text-sm">
        <span className="text-muted-foreground">{changed ? "The diagram previews these unsaved changes. Agents are not affected until you save." : "Change a setting below to preview it here first."}</span>
        <div className="flex gap-2"><Button variant="outline" disabled={!changed} onClick={() => { setIngressDraft(null); setEgressDraft(null); setIngressKey((key) => key + 1); setAttachDraft(Object.fromEntries(presets.map((p) => [presetName(p), p.spec?.attach || "optional"]))); }}>Discard</Button><Button disabled={!canReview} onClick={() => setReviewOpen(true)}>Review and save</Button></div>
      </div>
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
          <span className="rounded border border-border px-2 py-1 text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">{egressMode}</span>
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
        {egressDraft === "restricted" && egressMode !== "restricted" && <div className="mt-4 space-y-2 text-xs text-amber-500"><p>On Cilium, open connections are cut within seconds; other network plugins may keep existing connections open.</p><p>Agents installed from npm need a route to their registry. Review the <a className="underline" href="/images">Images page</a> if you use restricted egress.</p></div>}
        </div>
      </Card>
      </div>

      <section className="space-y-3">
        <div className="flex items-center justify-between gap-3">
          <div>
            <h3 className="text-sm font-semibold">Egress presets ({sortedPresets.length} presets)</h3>
            <p className="mt-1 text-xs text-muted-foreground">
              Required presets apply to every agent; Default presets apply to new and existing agents; Optional presets are chosen by owners.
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
            onAttachChange={(name, mode) => { setSaveResult(""); setAttachDraft((current) => ({ ...current, [name]: mode })); }}
          />
        )}
      </section>

      <ConfirmDialog open={reviewOpen} onOpenChange={setReviewOpen} title="Review network changes" description={<div className="space-y-2"><p>Ingress mode: {network?.mode || "open"} → {draftMode}</p><p>Ingress peers: {JSON.stringify(network?.ingressFrom || EMPTY_NETWORK_PEERS) === JSON.stringify(draftPeers) ? "unchanged" : `${JSON.stringify(network?.ingressFrom || EMPTY_NETWORK_PEERS)} → ${JSON.stringify(draftPeers)}`}</p><p>Egress mode: {network?.agentEgress || "open"} → {draftEgress}</p>{draftEgress === "restricted" && (network?.agentEgress || "open") !== "restricted" && <div className="space-y-1 rounded border border-amber-500/40 p-2 text-amber-500"><p>On Cilium, open connections are cut within seconds; other network plugins may keep them.</p><p>Agents installed from npm need a route to the registry. Review <a className="underline" href="/images">Images</a>.</p></div>}<div>Attach changes:{presets.filter((p) => (attachDraft[presetName(p)] || p.spec?.attach || "optional") !== (p.spec?.attach || "optional")).map((p) => <p key={presetName(p)}>{presetName(p)}: {p.spec?.attach || "optional"} → {attachDraft[presetName(p)]}</p>)}{!presets.some((p) => (attachDraft[presetName(p)] || p.spec?.attach || "optional") !== (p.spec?.attach || "optional")) && <p>none</p>}</div><p>Affected agents ({preview?.changedAgents?.length || 0}): {(preview?.changedAgents || []).slice(0, 10).map((agent) => agent.name).join(", ") || "none"}</p><p>Default presets added: {preview?.defaultPresetsAdded?.join(", ") || "none"}</p>{preview?.warnings?.map((warning, index) => <p key={index} className="text-amber-500">{warning.agent?.name}: {warning.reason}</p>)}</div>} confirmLabel="Save network settings" confirmDisabled={!previewCurrent || previewLoading || !!previewError} destructive={false} onConfirm={saveAll} />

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
