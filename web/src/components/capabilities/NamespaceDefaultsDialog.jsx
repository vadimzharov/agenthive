import React, { useEffect, useMemo, useState } from "react";
import { Lock } from "lucide-react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { Dialog, DialogContent, DialogHeader, DialogBody, DialogFooter } from "../ui/dialog";
import { capabilityIdsOf } from "./CatalogList";

// Capability namespace defaults (#327, mockup screen 16): the ResourceQuota
// and LimitRange every hive-<id>-<short> namespace gets unless its definition
// sets its own. GET/PUT /api/settings/capability-namespace-defaults.

// Built-in values, shown as placeholders: an empty field means "default".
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
  { key: "quotaCpuRequests", label: "CPU requests" },
  { key: "quotaMemoryRequests", label: "Memory requests" },
  { key: "quotaMemoryLimits", label: "Memory limits" },
  { key: "quotaStorageRequests", label: "Storage" },
  { key: "quotaMaxPods", label: "Pods" },
  { key: "quotaMaxPvcs", label: "PVCs" },
];

const LIMIT_FIELDS = [
  { key: "defaultRequestCpu", label: "Default CPU request" },
  { key: "defaultRequestMemory", label: "Default memory request" },
  { key: "defaultLimitMemory", label: "Default memory limit" },
];

// The API returns the effective values; a field equal to its built-in value
// is shown empty with the built-in as the placeholder.
function toForm(data) {
  const form = {};
  for (const key of Object.keys(BUILTIN)) {
    const v = data?.[key] || "";
    form[key] = v === BUILTIN[key] ? "" : v;
  }
  return form;
}

function SectionTitle({ children }) {
  return <div className="mb-2 text-[11px] font-semibold uppercase tracking-[0.06em] text-muted-foreground">{children}</div>;
}

function Field({ field, value, onChange }) {
  const id = `ns-default-${field.key}`;
  return (
    <div>
      <label htmlFor={id} className="mb-1 block text-xs font-semibold text-foreground">{field.label}</label>
      <Input id={id} value={value} placeholder={BUILTIN[field.key]} onChange={(e) => onChange(field.key, e.target.value)} className="h-9" />
    </div>
  );
}

export function NamespaceDefaultsDialog({ open, onClose, capabilities = [], instances = [] }) {
  const [form, setForm] = useState(() => toForm(null));
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!open) return;
    setLoading(true);
    setError("");
    api.getCapabilityNamespaceDefaults()
      .then((data) => setForm(toForm(data)))
      .catch((err) => setError(err.message))
      .finally(() => setLoading(false));
  }, [open]);

  const onChange = (key, value) => setForm((f) => ({ ...f, [key]: value }));

  async function handleSave() {
    setError("");
    setSaving(true);
    try {
      const payload = Object.fromEntries(Object.entries(form).map(([k, v]) => [k, v.trim()]));
      await api.setCapabilityNamespaceDefaults(payload);
      onClose();
    } catch (err) {
      // Keep the typed values; the server names the bad field.
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  // Which namespaces these defaults reach: extensions that declare a
  // namespace, one per agent using each. k8s-sandbox and BuildKit's build
  // namespace (core) have their own settings.
  const reach = useMemo(() => {
    const caps = capabilities.filter((c) => c.tier === "extension" && c.id !== "k8s-sandbox" && c.adds?.namespaces?.length > 0);
    const namespaces = caps.reduce((n, c) => n + instances.filter((inst) => capabilityIdsOf(inst).includes(c.id)).length, 0);
    return { namespaces, caps: caps.map((c) => c.displayName || c.id) };
  }, [capabilities, instances]);

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent size="lg">
        <DialogHeader
          title="Capability namespace defaults"
          description={<>Applied to every <code className="rounded bg-muted px-1 text-xs">hive-&lt;id&gt;-&lt;short&gt;</code> namespace whose definition sets no quota of its own.</>}
        />
        <DialogBody className="space-y-5">
          {loading ? (
            <p className="py-6 text-center text-sm text-muted-foreground">Loading…</p>
          ) : (
            <>
              <div>
                <SectionTitle>ResourceQuota</SectionTitle>
                <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                  {QUOTA_FIELDS.map((f) => <Field key={f.key} field={f} value={form[f.key]} onChange={onChange} />)}
                </div>
              </div>
              <div>
                <SectionTitle>LimitRange (per container, when the chart sets none)</SectionTitle>
                <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                  {LIMIT_FIELDS.map((f) => <Field key={f.key} field={f} value={form[f.key]} onChange={onChange} />)}
                </div>
              </div>
              <ul className="space-y-1.5 border-t border-border pt-3 text-xs leading-relaxed text-muted-foreground">
                <li className="flex items-start gap-1.5">
                  <Lock className="mt-0.5 h-3 w-3 shrink-0" />
                  <span>Fixed for every capability namespace: PSA baseline at most, default-deny NetworkPolicy, no LoadBalancer or NodePort Services.</span>
                </li>
                <li>
                  Currently applies to <b className="text-foreground">{reach.namespaces} {reach.namespaces === 1 ? "namespace" : "namespaces"}</b> from {reach.caps.length} {reach.caps.length === 1 ? "capability" : "capabilities"}{reach.caps.length ? ` (${reach.caps.join(", ")})` : ""}. The Kubernetes sandbox uses its own settings.
                </li>
              </ul>
              {error && <p role="alert" className="text-xs text-red-400">{error}</p>}
            </>
          )}
        </DialogBody>
        <DialogFooter>
          <span className="mr-auto text-xs text-muted-foreground">Changing these marks the affected agents Update available.</span>
          <Button variant="secondary" onClick={onClose} disabled={saving}>Cancel</Button>
          <Button onClick={handleSave} disabled={saving || loading}>{saving ? "Saving…" : "Save"}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
