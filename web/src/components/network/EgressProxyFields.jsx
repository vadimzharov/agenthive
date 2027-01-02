import React, { useState, useEffect, useCallback } from "react";
import { AlertTriangle } from "lucide-react";
import {
  formatNoProxy, parseNoProxy,
  missingNoProxyPresets, proxyModeLabel, modelProxyWarning,
  formatAlwaysSkipped
} from "./egressProxyFields.js";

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
  onAddName,
  alwaysSkipped,
}) {
  const isRequired = mode === "required";
  const proxyEnabled = isRequired || proxyOn;

  // Keep raw text in the input field so the user can type freely.
  // Convert to list only for warnings and when sending to the parent.
  const [noProxyText, setNoProxyText] = useState(() => formatNoProxy(noProxy));
  useEffect(() => { setNoProxyText(formatNoProxy(noProxy)); }, [noProxy]);

  // Names already skipped by the presets' noProxy fields
  const presetSkipped = new Set(
    (effectivePresets || []).flatMap((p) => p.spec?.noProxy || p.noProxy || []),
  );

  // Always-skipped names: from the API if provided, otherwise a default sentence
  const alwaysSkippedText = formatAlwaysSkipped(alwaysSkipped);

  // Parse raw text for warnings
  const noProxyList = parseNoProxy(noProxyText);

  // Names no preset carries (warning)
  const missingPresets = proxyEnabled
    ? missingNoProxyPresets(noProxyList, effectivePresets || [])
    : [];

  const warning = modelProxyWarning(modelWarning);
  const handleNoProxyChange = useCallback((e) => {
    setNoProxyText(e.target.value);
    onChange?.({ noProxy: e.target.value });
  }, [onChange]);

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
      {warning && (
        <div className="flex items-start gap-2.5 rounded-md border border-orange-500/40 bg-orange-500/5 p-2.5 text-xs text-orange-300">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div className="min-w-0 flex-1">
            <p>
              <strong>This agent couldn't reach its model.</strong>{" "}
              The proxy refuses{" "}
              <code className="rounded bg-muted px-1 py-0.5 text-[11px]">{warning.host}</code>
              {warning.needsNoProxy
                ? ", because it's a private address. Add the name to Skip the proxy for."
                : warning.presets?.length
                  ? `, because it's a private address. The preset "${warning.presets[0].displayName || warning.presets[0].name}" opens it.`
                  : `, because it's a private address. Add a preset that opens it.`}
            </p>
          </div>
          {onAddPreset && (
            <div className="flex shrink-0 gap-2">
              {warning.needsNoProxy && onAddName && (
                <button
                  type="button"
                  onClick={() => onAddName(warning.host)}
                  className="rounded-md border border-border bg-background px-2.5 py-1 text-xs font-medium hover:bg-muted"
                >
                  Add name
                </button>
              )}
              {warning.presets?.length && (
                <button
                  type="button"
                  onClick={() => {
                    onAddPreset(warning.presets[0]);
                    if (warning.needsNoProxy && onAddName) onAddName(warning.host);
                  }}
                  className="rounded-md border border-border bg-background px-2.5 py-1 text-xs font-medium hover:bg-muted"
                >
                  Add preset
                </button>
              )}
            </div>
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
            value={noProxyText}
            onChange={handleNoProxyChange}
            placeholder="git.corp.example, .internal.example"
            className="w-full rounded-md border border-border bg-background px-3 py-2 font-mono text-xs text-foreground"
          />
          <p className="text-xs text-muted-foreground">
            Names to connect to directly. Each one also needs a preset that opens it.
            {" "}Already skipped: {alwaysSkippedText},
            {presetSkipped.size > 0
              ? ` and ${[...presetSkipped].map((n) => (
                <code key={n} className="rounded bg-muted px-1 py-0.5 text-[11px]">{n}</code>
              ))}`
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
 * Uses the same row structure as NetworkStep and AgentPresetEditor.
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
        const isPresetRequired = preset.spec?.attach === "required";
        const isInvalid = preset.status?.conditions?.some((c) => c.type === "Valid" && c.status === "False");
        const invalidReason = preset.status?.conditions?.find((c) => c.type === "Valid" && c.status === "False")?.reason || "";
        const disabled = isPresetRequired || (isRequired && opensInternetDirectly);
        const checked = selected.includes(name);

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
                if (disabled) return;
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
                {isPresetRequired && (
                  <span className="rounded border border-orange-500/40 px-1.5 py-0.5 text-[10.5px] font-semibold uppercase tracking-wider text-orange-400">
                    Required by your admin
                  </span>
                )}
                {proxyEnabled && opensInternetDirectly && !isPresetRequired && (
                  <span className={`rounded border px-1.5 py-0.5 text-[10.5px] font-semibold uppercase tracking-wider ${isRequired ? "border-orange-500/40 text-orange-400" : "border-orange-500/40 text-orange-400"}`}>
                    {isRequired ? "Not with the proxy" : "Around the proxy"}
                  </span>
                )}
              </span>
              <p className="mt-1 text-xs text-muted-foreground">
                {isInvalid
                  ? `Invalid: ${invalidReason}`
                  : isPresetRequired
                    ? "Required by your admin."
                    : desc +
                      (proxyEnabled && noProxyNames?.length
                        ? `. Skips the proxy for ${noProxyNames.join(", ")}`
                        : "")}
              </p>
              {proxyEnabled && opensInternetDirectly && checked && !disabled && (
                <p className="mt-1 text-xs text-orange-400">
                  With this preset, the agent can go around the proxy. Remove it to send all web traffic through the proxy.
                </p>
              )}
              {/* Show preset rule summaries */}
              {preset.spec?.egress?.length || preset.spec?.hosts?.length ? (
                <div className="mt-1 space-y-0.5 text-xs text-muted-foreground">
                  {(preset.spec.egress || []).slice(0, 2).map((rule, i) => (
                    <span key={i} className="inline-block">→ {summarizeRule(rule)}</span>
                  ))}
                  {(preset.spec.hosts || []).slice(0, 2).map((host, i) => (
                    <span key={`h-${i}`} className="inline-block">→ {host.names?.join(", ") || host}</span>
                  ))}
                </div>
              ) : null}
            </div>
          </label>
        );
      })}
    </div>
  );
}

// Minimal rule summary for the checkbox display
function summarizeRule(rule) {
  const to = rule.to || [];
  const ports = rule.ports || [];
  const parts = [];
  if (to.length) {
    const cidrs = to.filter((t) => t.ipBlock?.cidr).map((t) => t.ipBlock.cidr);
    if (cidrs.length) parts.push(cidrs.join(", "));
  }
  if (ports.length) {
    const portStrs = ports.map((p) => `${p.protocol || "TCP"} ${p.port}`);
    parts.push(portStrs.join(", "));
  }
  return parts.join(", ") || "standard rule";
}
