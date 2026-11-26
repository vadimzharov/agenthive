import React, { useEffect, useMemo, useState } from "react";
import { Lock } from "lucide-react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Input } from "../ui/input";

/* Built-in defaults — used as placeholders when the admin has not set a value. */
const BUILTIN = {
  quotaMaxPods: "10",
  quotaCpuRequests: "4",
  quotaMemoryRequests: "8Gi",
  quotaMemoryLimits: "16Gi",
  quotaStorageRequests: "50Gi",
  quotaMaxPvcs: "10",
  defaultRequestCpu: "250m",
  defaultRequestMemory: "512Mi",
  defaultLimitMemory: "2Gi",
};

const QUOTA_FIELDS = [
  { key: "quotaMaxPods", label: "Pods" },
  { key: "quotaCpuRequests", label: "CPU requests" },
  { key: "quotaMemoryRequests", label: "Memory requests" },
  { key: "quotaMemoryLimits", label: "Memory limits" },
  { key: "quotaStorageRequests", label: "Storage" },
  { key: "quotaMaxPvcs", label: "PVCs" },
];

const LIMIT_FIELDS = [
  { key: "defaultRequestCpu", label: "Default CPU request" },
  { key: "defaultRequestMemory", label: "Default memory request" },
  { key: "defaultLimitMemory", label: "Default memory limit" },
];

function fieldInput({ key, label, value, builtin, onChange }) {
  const v = value && value !== builtin ? value : "";
  const hint = (!v || v === "") ? builtin : null;
  return (
    <div className="field">
      <label className="block text-xs font-medium text-muted-foreground mb-1">{label}</label>
      <Input
        value={v}
        onChange={(e) => onChange(key, e.target.value)}
        placeholder={hint}
        className="h-9"
      />
    </div>
  );
}

export function NamespaceDefaultsDialog({ open, onClose, capabilities, instances }) {
  const [data, setData] = useState(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    if (!open) return;
    setLoading(true);
    setError("");
    setJustSaved(false);
    api.getCapabilityNamespaceDefaults()
      .then((d) => { setData(d); })
      .catch((err) => setError(err.message))
      .finally(() => setLoading(false));
  }, [open]);

  function onChange(key, value) {
    setData((prev) => ({ ...prev, [key]: value }));
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    setJustSaved(false);
    try {
      /* Empty strings sent back to the API mean "use default". */
      const payload = { ...data };
      await api.setCapabilityNamespaceDefaults(payload);
      setJustSaved(true);
      setTimeout(onClose, 600);
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  /* Compute N namespaces from M capabilities (names). */
  const nsInfo = useMemo(() => {
    const nsCaps = capabilities
      .filter((c) => c.id !== "k8s-sandbox" && c.adds?.namespaces && c.adds.namespaces.length > 0);
    let totalNs = 0;
    const names = [];
    for (const c of nsCaps) {
      const count = instances.filter((inst) => {
        const spec = inst?.spec || {};
        if (spec.capabilities && typeof spec.capabilities === "object") {
          return spec.capabilities[c.id] != null;
        }
        /* Legacy flags */
        const flagMap = {
          "k8s-sandbox": "k8sSandboxEnabled",
          "k8s-awareness": "k8sAwarenessEnabled",
          "code-server": "codeServerEnabled",
          registry: "registryEnabled",
          buildkit: "buildkitEnabled",
          browser: "browserEnabled",
        };
        const flag = flagMap[c.id];
        if (flag) return spec[flag] === true;
        return false;
      }).length;
      totalNs += count;
      names.push(c.displayName || c.id);
    }
    return { totalNs, count: nsCaps.length, names };
  }, [capabilities, instances]);

  if (!open) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40">
      <div className="w-full max-w-2xl rounded-lg border bg-background shadow-lg">
        <div className="flex items-start justify-between border-b p-4">
          <div>
            <h3 className="text-base font-semibold">Capability namespace defaults</h3>
            <p className="mt-1 text-sm text-muted-foreground">
              Applied to every <code className="text-xs">hive-&lt;id&gt;-&lt;short&gt;</code> namespace whose definition sets no quota of its own.
            </p>
          </div>
          <Button variant="ghost" size="icon" onClick={onClose} className="h-7 w-7">
            ✕
          </Button>
        </div>

        {loading ? (
          <div className="p-8 text-center text-sm text-muted-foreground">Loading…</div>
        ) : (
          <div className="p-4 space-y-5 max-h-[70vh] overflow-y-auto">
            {error && !justSaved && <p className="text-sm text-destructive">{error}</p>}

            <div>
              <div className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">ResourceQuota</div>
              <div className="grid grid-cols-4 gap-3">
                {QUOTA_FIELDS.map((f) => fieldInput({ key: f.key, label: f.label, value: data?.[f.key], builtin: BUILTIN[f.key], onChange }))}
              </div>
            </div>

            <div>
              <div className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">LimitRange (per container, when the chart sets none)</div>
              <div className="grid grid-cols-3 gap-3">
                {LIMIT_FIELDS.map((f) => fieldInput({ key: f.key, label: f.label, value: data?.[f.key], builtin: BUILTIN[f.key], onChange }))}
              </div>
            </div>

            <ul className="space-y-2 text-xs text-muted-foreground">
              <li className="flex items-start gap-2">
                <Lock className="h-3.5 w-3.5 shrink-0 mt-0.5" />
                <span>Fixed for every capability namespace: PSA baseline at most, default-deny NetworkPolicy, no LoadBalancer or NodePort Services.</span>
              </li>
              <li>
                Currently applies to <b className="text-foreground">{nsInfo.totalNs} namespaces</b> from {nsInfo.count} capabilities ({nsInfo.names.join(", ")}).
              </li>
              <li className="italic">k8s-sandbox uses its own settings.</li>
            </ul>
          </div>
        )}

        <div className="flex items-center justify-between border-t p-4">
          <span className="text-xs text-muted-foreground">Changing these marks the affected agents Update available.</span>
          <div className="flex items-center gap-2">
            {justSaved && <span className="text-sm text-muted-foreground">Saved.</span>}
            <Button variant="secondary" onClick={onClose} disabled={saving}>Cancel</Button>
            <Button onClick={handleSave} disabled={saving || loading}>{saving ? "Saving…" : "Save"}</Button>
          </div>
        </div>
      </div>
    </div>
  );
}
