import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { SchemaRenderer } from "./SchemaRenderer";

export function FleetSettings({ id, instances = [], onSaved }) {
  const [schema, setSchema] = useState([]);
  const [values, setValues] = useState({});
  const [dirty, setDirty] = useState({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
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
      .catch((err) => setError(err.message))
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
      await api.setCapabilityFleetSettings(id, { values });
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
  if (error && !loading) return <p className="text-sm text-destructive">Failed to load: {error}</p>;

  const isBuildkit = id === "buildkit";
  const isolation = values.isolation;

  return (
    <div className="space-y-5">
      <Card className="p-5">
        <h4 className="mb-1 text-sm font-semibold">Fleet settings</h4>
        <p className="mb-4 text-xs text-muted-foreground">
          These settings apply fleet-wide. Changes take effect when agents are next created or updated.
        </p>
        <SchemaRenderer schema={schema} values={values} onChange={update} />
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
