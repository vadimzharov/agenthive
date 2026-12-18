import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { Checkbox } from "../ui/checkbox";
import { SchemaRenderer } from "./SchemaRenderer";
import { defaultValue } from "./schemaDefaults";
import { presetRuleSummaries, presetIsInvalid } from "../network/egressPresetHelpers.js";

export function FleetSettings({ id, instances = [], onSaved, onNavigate }) {
  const [schema, setSchema] = useState([]);
  const [values, setValues] = useState({});
  const [overridden, setOverridden] = useState([]);
  const [dirty, setDirty] = useState({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
  const [loadError, setLoadError] = useState("");
  const [runtimeClasses, setRuntimeClasses] = useState([]);
  const [runtimeClassesLoading, setRuntimeClassesLoading] = useState(true);
  // Build egress: egress presets and agent egress mode.
  const [egressPresets, setEgressPresets] = useState([]);
  const [agentEgress, setAgentEgress] = useState("open");

  useEffect(() => {
    Promise.all([
      api.getCapabilityFleetSettings(id),
      api.listRuntimeClasses().catch(() => []),
      api.listEgressPresets().catch(() => []),
      api.getNetworkPolicySettings().catch(() => ({})),
    ])
      .then(([response, rc, presets, netSettings]) => {
        setSchema(response.schema);
        setValues(response.values);
        setOverridden(response.overridden || []);
        setDirty({});
        setRuntimeClasses(rc);
        setEgressPresets(presets || []);
        setAgentEgress(netSettings.agentEgress || "open");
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
      const response = await api.setCapabilityFleetSettings(id, { values: changed });
      setValues(response.values);
      setOverridden(response.overridden || []);
      setSaved(true);
      setDirty({});
      onSaved?.();
    } catch (err) {
      setError(err.message);
    } finally {
      setSaving(false);
    }
  }

  async function resetSetting(key) {
    setError("");
    setSaving(true);
    setSaved(false);
    try {
      const response = await api.setCapabilityFleetSettings(id, { values: { [key]: null } });
      setValues(response.values);
      setOverridden(response.overridden || []);
      setDirty({});
      setSaved(true);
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
  // Build egress fields: filter from SchemaRenderer (stringArray isn't supported).
  const buildEgressKeys = new Set(["defaultBuildEgressPresets"]);
  const buildEgressPresets = Array.isArray(values.defaultBuildEgressPresets) ? values.defaultBuildEgressPresets : [];
  const ownersMayChange = values.ownersMayChangeBuildEgress === true;

  return (
    <div className="space-y-5">
      <Card className="p-5">
        <h4 className="mb-1 text-sm font-semibold">Fleet settings</h4>
        <p className="mb-4 text-xs text-muted-foreground">
          These settings apply fleet-wide. Changes take effect when agents are next created or updated.
        </p>
        {/* Core-specific UI (allowed for core capabilities): buildkit's runtime class is a dropdown of the cluster's RuntimeClasses. */}
        <SchemaRenderer schema={isBuildkit ? schema.filter((s) => s.key !== "runtimeClassName" && !buildEgressKeys.has(s.key)) : schema} values={values} onChange={update} showPullCredential onNavigate={onNavigate} />
        {schema.filter((setting) => overridden.some((key) => key === setting.key || key.startsWith(`${setting.key}.`))).map((setting) => {
          const defaultImage = setting.key === "image" ? defaultValue(setting) : null;
          const defaultLabel = defaultImage?.repository ? ` (${defaultImage.repository}:${defaultImage.tag || "latest"})` : "";
          const name = setting.label || setting.key;
          return <div key={setting.key} className="mt-2 flex justify-end">
            <Button variant="ghost" size="sm" disabled={saving || hasChanges} onClick={() => resetSetting(setting.key)}>
              Reset {name} to default{defaultLabel}
            </Button>
          </div>;
        })}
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
        {/* Build egress section (screen 15): custom preset picker for build egress. */}
        {isBuildkit && agentEgress === "restricted" && (
          <div className="mt-4 rounded-lg border border-border p-4 space-y-3">
            <div className="flex items-center justify-between">
              <h5 className="text-sm font-semibold">Build egress</h5>
              <span className="rounded-full border border-accent/50 px-2 py-0.5 text-[10px] font-medium uppercase tracking-wide text-accent">applies while Agent egress is Restricted</span>
            </div>
            <p className="text-xs text-muted-foreground">
              Where image builds may connect: base-image pulls and downloads in <code className="text-[11px]">RUN</code> steps. Chosen from the egress presets on the Network page.
            </p>
            <div>
              <label className="mb-1 block text-xs font-medium">Default build egress</label>
              <div className="space-y-1">
                {egressPresets.map((preset) => {
                  const checked = buildEgressPresets.includes(preset.name);
                  const invalid = presetIsInvalid(preset);
                  const summaries = presetRuleSummaries(preset);
                  return (
                    <label key={preset.name} className="flex items-start gap-2 text-sm">
                      <Checkbox
                        checked={checked}
                        disabled={invalid}
                        onCheckedChange={(checked) => update("defaultBuildEgressPresets", checked ? [...buildEgressPresets, preset.name] : buildEgressPresets.filter((n) => n !== preset.name))}
                      />
                      <div className="min-w-0">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate">{preset.spec?.displayName || preset.name}</span>
                          {invalid && <span className="text-[10px] text-red-400">(invalid)</span>}
                        </div>
                        {summaries.length > 0 && <div className="text-xs text-muted-foreground">{summaries[0]}</div>}
                      </div>
                    </label>
                  );
                })}
                {egressPresets.length === 0 && <p className="text-xs text-muted-foreground">No egress presets available. Create them on the Network page.</p>}
              </div>
            </div>
            <div className="flex items-start gap-2.5">
              <Checkbox
                checked={ownersMayChange}
                onCheckedChange={(checked) => update("ownersMayChangeBuildEgress", checked === true)}
              />
              <div>
                <span className="text-xs font-medium">Owners may change build egress</span>
                <p className="text-xs text-muted-foreground">Owners choose from the same presets in the agent's Docker build settings. They never write rules.</p>
              </div>
            </div>
            <div className="flex items-start gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-200">
              <span className="mt-0.5 shrink-0">
                <svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"/><path d="M12 9v4"/><path d="M12 17h.01"/></svg>
              </span>
              <span>An agent with Docker build can reach whatever build egress allows, through <code className="text-[11px]">RUN</code> steps in the Dockerfiles it writes. NetworkPolicy can&apos;t tell BuildKit&apos;s own downloads from <code className="text-[11px]">RUN</code> steps.</span>
            </div>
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
