import React from "react";
import { Info, AlertTriangle } from "lucide-react";
import { formatNoProxy, missingNoProxyPresets, proxyModeLabel } from "./egressProxyFields.js";

/**
 * Shared egress proxy form fields used by the Network page, agent's Network tab,
 * and (by part U2) the create/edit dialogs and templates.
 *
 * Props come in, changes go out via onChange — no API requests inside.
 */
export function EgressProxyFields({
  mode,
  proxyOn,
  noProxy,
  presets,
  effectivePresets,
  onChange,
  modelWarning,
  onAddPreset,
}) {
  const isRequired = mode === "required";
  const proxyEnabled = isRequired || proxyOn;

  // Names already skipped by the presets' noProxy fields
  const presetSkipped = new Set(
    (effectivePresets || []).flatMap((p) => p.spec?.noProxy || p.noProxy || []),
  );

  // Always-skipped names (agent's own services, Kubernetes API)
  const alwaysSkipped = ["localhost", ".svc", ".cluster.local"];

  // Names no preset carries (warning)
  const missingPresets = proxyEnabled
    ? missingNoProxyPresets(noProxy, effectivePresets || [])
    : [];

  return (
    <div className="space-y-4">
      {/* Use the egress proxy checkbox */}
      <div className="font-medium text-xs uppercase tracking-wider text-muted-foreground">
        Egress proxy
      </div>
      <label className={`flex cursor-pointer items-start gap-3 rounded-lg border px-3 py-2.5 text-sm transition ${isRequired || proxyEnabled ? "border-amber-500/40" : "border-border"}`}>
        <input
          type="checkbox"
          checked={isRequired || proxyOn}
          disabled={isRequired}
          onChange={(e) => onChange?.({ proxyOn: e.target.checked })}
          className="mt-0.5 shrink-0 accent-amber-500"
        />
        <div className="min-w-0 flex-1">
          <span className="flex items-center gap-2">
            <span className="font-semibold text-[13.5px]">Use the egress proxy</span>
            {mode !== "off" && (
              <span className={`rounded border px-1.5 py-0.5 text-[10.5px] font-semibold uppercase tracking-wider ${isRequired ? "border-orange-500/40 text-orange-400" : mode === "default" ? "border-amber-500/40 text-amber-400" : "border-border text-muted-foreground"}`}>
                {proxyModeLabel(mode)}
              </span>
            )}
          </span>
          <p className="mt-1 text-xs text-muted-foreground">
            {isRequired ? "Required by your admin. " : ""}
            Web traffic, Git and Docker builds go out through AgentHive's proxy, which logs each host and refuses private addresses. The agent can still reach any public host.
          </p>
        </div>
      </label>

      {/* Model unreachable warning */}
      {modelWarning && (
        <div className="flex items-start gap-2.5 rounded-md border border-orange-500/40 bg-orange-500/5 p-2.5 text-xs text-orange-300">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div className="min-w-0 flex-1">
            <p>
              <strong>This agent couldn't reach its model.</strong>{" "}
              <code className="rounded bg-muted px-1 py-0.5 text-[11px]">{modelWarning.host}</code>{" "}
              is inside the cluster, and the proxy refuses such addresses.
              {modelWarning.presets?.length
                ? ` The preset "${modelWarning.presets[0]}" opens it.`
                : " Add a preset that opens it."}
            </p>
          </div>
          {modelWarning.presets?.length && onAddPreset && (
            <button
              type="button"
              onClick={() => onAddPreset(modelWarning.presets[0])}
              className="shrink-0 rounded-md border border-border bg-background px-2.5 py-1 text-xs font-medium hover:bg-muted"
            >
              Add preset
            </button>
          )}
        </div>
      )}

      {/* NO_PROXY field */}
      {proxyEnabled && (
        <div className="space-y-2">
          <label className="mt-2 block text-sm font-semibold">
            Skip the proxy for{" "}
            <small className="font-normal text-muted-foreground">(NO_PROXY, optional)</small>
          </label>
          <input
            type="text"
            value={formatNoProxy(noProxy)}
            onChange={(e) => onChange?.({ noProxy: e.target.value })}
            placeholder="git.corp.example, .internal.example"
            className="w-full rounded-md border border-border bg-background px-3 py-2 font-mono text-xs text-foreground"
          />
          <p className="text-xs text-muted-foreground">
            Names to connect to directly. Each one also needs a preset that opens it.
            {" "}Already skipped: {alwaysSkipped.join(", ")},
            {presetSkipped.size > 0
              ? ` and ${[...presetSkipped].map((n) => `<code className="rounded bg-muted px-1 py-0.5 text-[11px]">${n}</code>`).join(", ")}`
              : ""}
            {" "}from its presets.
          </p>
          {missingPresets.length > 0 && (
            <div className="flex items-start gap-2.5 rounded-md border border-orange-500/40 bg-orange-500/5 p-2.5 text-xs text-orange-300">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
              <p>
                Check that a preset opens{" "}
                {missingPresets.map((n) => (
                  <code key={n} className="rounded bg-muted px-1 py-0.5 text-[11px]">{n}</code>
                ))}.
                {" "}AgentHive can't tell from a name, and without a preset the connection fails.
              </p>
            </div>
          )}
        </div>
      )}

      {/* Presets section */}
      <div className="mt-4">
        <div className="font-medium text-xs uppercase tracking-wider text-muted-foreground">
          {proxyEnabled ? "Direct connections (egress presets)" : "Egress presets"}
        </div>
        {proxyEnabled && (
          <p className="mt-1 text-xs text-muted-foreground">
            These go around the proxy and aren't logged. Use them for private addresses,
            and for traffic that isn't web or Git, such as databases.
          </p>
        )}
      </div>
      {/* Presets checkboxes — passed in from the parent, rendered in a shared structure */}
      <EgressPresetCheckboxes
        presets={presets}
        selected={effectivePresets?.map((p) => p.name || p.metadata?.name) || []}
        mode={mode}
        proxyEnabled={proxyEnabled}
        onChange={(selectedNames) => onChange?.({ presets: selectedNames })}
      />
    </div>
  );
}

/**
 * Renders the preset checkboxes with proxy-aware labels.
 */
function EgressPresetCheckboxes({ presets, selected, mode, proxyEnabled, onChange }) {
  if (!presets?.length) return null;

  const isRequired = mode === "required";
  return (
    <div className="mt-3 space-y-2">
      {presets.map((preset) => {
        const name = preset.name || preset.metadata?.name;
        const displayName = preset.displayName || preset.spec?.displayName || name;
        const desc = preset.description || preset.spec?.description || "";
        const opensInternetDirectly = preset.opensInternetDirectly || preset.spec?.opensInternetDirectly;
        const noProxyNames = preset.noProxy || preset.spec?.noProxy || [];
        const disabled = isRequired && opensInternetDirectly;
        const checked = selected.includes(name) && !disabled;

        return (
          <label
            key={name}
            className={`flex cursor-pointer items-start gap-3 rounded-lg border px-3 py-2.5 text-sm transition ${disabled ? "cursor-default opacity-60" : "border-border"}`}
          >
            <input
              type="checkbox"
              checked={checked}
              disabled={disabled}
              onChange={(e) => {
                const next = e.target.checked
                  ? [...selected, name]
                  : selected.filter((n) => n !== name);
                onChange(next);
              }}
              className="mt-0.5 shrink-0 accent-amber-500"
            />
            <div className="min-w-0 flex-1">
              <span className="flex items-center gap-2">
                <span className="font-semibold text-[13.5px]">{displayName}</span>
                {proxyEnabled && opensInternetDirectly && (
                  <span className={`rounded border px-1.5 py-0.5 text-[10.5px] font-semibold uppercase tracking-wider ${disabled ? "border-orange-500/40 text-orange-400" : "border-orange-500/40 text-orange-400"}`}>
                    {disabled ? "Not with the proxy" : "Around the proxy"}
                  </span>
                )}
              </span>
              <p className="mt-1 text-xs text-muted-foreground">
                {disabled
                  ? "Opens the internet directly. Your admin requires the proxy."
                  : desc +
                    (proxyEnabled && noProxyNames?.length
                      ? `. Skips the proxy for ${noProxyNames[0]}`
                      : "")}
              </p>
              {proxyEnabled && opensInternetDirectly && checked && !disabled && (
                <p className="mt-1 text-xs text-orange-400">
                  With this preset, the agent can go around the proxy. Remove it to send all web traffic through the proxy.
                </p>
              )}
            </div>
          </label>
        );
      })}
    </div>
  );
}
