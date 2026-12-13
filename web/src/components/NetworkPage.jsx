import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Plus, Shield, ShieldCheck, CircleAlert } from "lucide-react";
import { api } from "../lib/api";
import { Button } from "./ui/button";
import { Card } from "./ui/card";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { IngressCard } from "./network/IngressCard";
import { EgressPresetsTable } from "./network/EgressPresetsTable";
import { EgressPresetEditor } from "./network/EgressPresetEditor";

function presetName(preset) { return preset.metadata?.name || preset.name; }

export function NetworkPage() {
  const [network, setNetwork] = useState(null);
  const [presets, setPresets] = useState([]);
  const [networkError, setNetworkError] = useState("");
  const [presetsError, setPresetsError] = useState("");
  const [loading, setLoading] = useState(true);
  const [editing, setEditing] = useState(null);
  const [deleteTarget, setDeleteTarget] = useState(null);
  const [deleteConflict, setDeleteConflict] = useState(null);
  const [egressTarget, setEgressTarget] = useState(null);
  const [notice, setNotice] = useState("");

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
      setPresets(Array.isArray(presetsResult.value) ? presetsResult.value : []);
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

  async function saveEgress(mode) {
    try {
      const saved = await api.setNetworkPolicySettings({
        mode: network.mode,
        ingressFrom: network.ingressFrom || [],
        agentEgress: mode,
      });
      setNetwork(saved);
      setEgressTarget(null);
      setNotice(`Agent egress is now ${mode}.`);
      setNetworkError("");
    } catch (error) {
      setNetworkError(error.message);
      if (error.status === 404 || error.status === 400 || error.status === 422) {
        setNotice("Agent egress is not available on this AgentHive version.");
      }
      throw error;
    }
  }

  async function savePreset(oldName, payload) {
    const saved = oldName
      ? await api.updateEgressPreset(oldName, payload)
      : await api.createEgressPreset(payload);
    setEditing(null);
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
      <div>
        <h2 className="text-lg font-semibold">Network</h2>
        <p className="mt-0.5 text-sm text-muted-foreground">
          Manage ingress, agent egress, and reusable egress presets.
        </p>
      </div>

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

      <IngressCard />

      <Card className="overflow-hidden">
        <div className="flex flex-wrap items-start justify-between gap-4 border-b border-border px-5 py-4">
          <div>
            <h3 className="text-sm font-semibold">Agent egress</h3>
            <p className="mt-1 text-xs text-muted-foreground">
              Choose whether agents can reach destinations outside their
              namespace and declared requirements.
            </p>
          </div>
          <div
            className="inline-flex rounded-md border border-border p-1"
            role="group"
            aria-label="Agent egress mode"
          >
            {["open", "restricted"].map((mode) => (
              <Button
                key={mode}
                size="sm"
                variant={egressMode === mode ? "default" : "ghost"}
                disabled={!egressAvailable || loading}
                onClick={() => mode !== egressMode && setEgressTarget(mode)}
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
        </div>
        <div className="px-5 py-4 text-sm">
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
              {network.ciliumAvailable
                ? "Cilium is available."
                : "Cilium is not available; standard Kubernetes network policies will be used."}
            </span>
          )}
        </div>
      </Card>

      <section className="space-y-3">
        <div className="flex items-center justify-between gap-3">
          <div>
            <h3 className="text-sm font-semibold">Egress presets</h3>
            <p className="mt-1 text-xs text-muted-foreground">
              Reusable destination rules attached to agents.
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
          />
        )}
      </section>

      <ConfirmDialog
        open={!!egressTarget}
        onOpenChange={(open) => !open && setEgressTarget(null)}
        title={`Set agent egress to ${egressTarget}?`}
        description={
          egressTarget === "restricted"
            ? getRestrictedDescription(presets)
            : getOpenDescription()
        }
        confirmLabel="Apply"
        destructive={false}
        onConfirm={() => saveEgress(egressTarget)}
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
        destructive={false}
        onConfirm={async () => setDeleteConflict(null)}
      />
    </div>
  );
}

function getRestrictedDescription(presets) {
  const defaultPresets = presets
    .filter((p) => p.spec?.attach === "default")
    .map((p) => p.spec?.displayName || p.metadata?.name || p.name);

  let text =
    "Every agent keeps only its internal connections and its presets. ";

  if (defaultPresets.length > 0) {
    text += `Default presets added to existing agents: ${defaultPresets.join(", ")}. `;
  }

  text +=
    "Applies to open connections too: on Cilium, connections the new rules don't allow are cut within seconds; with other network plugins, existing connections may continue until they close.";

  return text;
}

function getOpenDescription() {
  return (
    "Agents can connect anywhere their cluster network allows. Egress policies are removed."
  );
}
