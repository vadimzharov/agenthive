import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { SchemaRenderer } from "./SchemaRenderer";

export function FleetSettings({ id, instances = [], onSaved, onNavigate }) {
  const [schema, setSchema] = useState([]);
  const [values, setValues] = useState({});
  const [dirty, setDirty] = useState({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
  const [loadError, setLoadError] = useState("");
  const [runtimeClasses, setRuntimeClasses] = useState([]);
  const [runtimeClassesLoading, setRuntimeClassesLoading] = useState(true);

  useEffect(() => {
    Promise.all([api.getCapabilityFleetSettings(id), api.listRuntimeClasses().catch(() => [])])
      .then(([response, rc]) => {
        setSchema(response.schema);
        setValues(response.values);
        setDirty({});
        setRuntimeClasses(rc);
      })
      .catch((err) => setLoadError(err.message))
      .finally(() => { setLoading(false); setRuntimeClassesLoading(false); });
  }, [id]);

  function update(key, value) {
    setDirty((prev) => ({ ...prev, [key]: true }));
    setValues((prev) => ({ ...prev, [key]: value }));
    setSaved(false);
  }

  async function handleSave() {
    setError("");
    setSaving(true);
    setSaved(false);
    try {
      // Send only what changed: the endpoint merges (#323), so untouched keys keep their stored values.
      const changed = Object.fromEntries(Object.keys(dirty).map((key) => [key, values[key]]));
      await api.setCapabilityFleetSettings(id, { values: changed });
      setSaved(true);
      setDirty({});
      onSaved?.();
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  const hasChanges = Object.keys(dirty).length > 0;

  if (loading) return <p className="py-5 text-sm text-muted-foreground">Loading…</p>;
  if (loadError) return <p className="text-sm text-destructive">Failed to load: {loadError}</p>;

  const isBuildkit = id === "buildkit";
  const isolation = values.isolation;

  return (
    <div className="space-y-5">
      <Card className="p-5">
        <h4 className="mb-1 text-sm font-semibold">Fleet settings</h4>
        <p className="mb-4 text-xs text-muted-foreground">
          These settings apply fleet-wide. Changes take effect when agents are next created or updated.
        </p>
        {/* Core-specific UI (allowed for core capabilities): buildkit's runtime class is a dropdown of the cluster's RuntimeClasses. */}
        <SchemaRenderer schema={isBuildkit ? schema.filter((s) => s.key !== "runtimeClassName") : schema} values={values} onChange={update} showPullCredential onNavigate={onNavigate} />
        {isBuildkit && (
          <div className="mt-3">
            <label className="text-sm font-medium" htmlFor="buildkit-runtime-class">Runtime class (kata)</label>
            <select id="buildkit-runtime-class" className="mt-1 h-9 w-full rounded-md border border-border bg-background px-3 text-sm" value={values.runtimeClassName || ""} onChange={(event) => update("runtimeClassName", event.target.value)}>
              <option value="">— none —</option>
              {runtimeClasses.map((rc) => { const name = rc.name || rc; return <option key={name} value={name}>{name}</option>; })}
              {values.runtimeClassName && !runtimeClasses.some((rc) => (rc.name || rc) === values.runtimeClassName) && <option value={values.runtimeClassName}>{values.runtimeClassName} (not on this cluster)</option>}
            </select>
          </div>
        )}
        {isBuildkit && (
          <div className="mt-4 space-y-3">
            {isolation === "privileged" && (
              <div className="rounded-md border border-red-500/30 bg-red-500/10 px-3 py-2 text-sm text-red-300">
                buildkitd runs privileged: anyone controlling an agent&apos;s builds can gain root on the node
              </div>
            )}
            {isolation === "rootless" && (
              <p className="text-xs text-muted-foreground">
                Needs Kubernetes ≥ 1.33 and runtime support for pod user namespace; turn off if buildkitd pods fail with a user-namespace error.
              </p>
            )}
            {isolation === "kata" && runtimeClassesLoading && (
              <p className="text-xs text-muted-foreground">Loading runtime classes…</p>
            )}
            {isolation === "kata" && !runtimeClassesLoading && runtimeClasses.length === 0 && (
              <div className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-200">
                No RuntimeClass available on this cluster. Kata isolation requires a Kata RuntimeClass.
              </div>
            )}
          </div>
        )}
        <div className="mt-4 flex items-center gap-2">
          <Button onClick={handleSave} disabled={saving || !hasChanges}>{saving ? "Saving…" : "Save"}</Button>
          {saved && !error && <span className="text-sm text-muted-foreground">Saved. Changes take effect when agents are updated.</span>}
          {error && <span className="text-sm text-destructive">{error}</span>}
        </div>
      </Card>
    </div>
  );
}
