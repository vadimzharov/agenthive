import React from "react";
import { Info, Lock } from "lucide-react";
import { Checkbox } from "../ui/checkbox";
import { Pill } from "./DialogStepper";
import { summarizeEgressRules } from "../network/egressRuleSummary";
import { presetIsInvalid, presetCondition } from "../network/egressPresetHelpers";
import { EgressPresetBadge } from "../network/EgressPresetBadge";
import { EgressProxyFields } from "../network/EgressProxyFields.jsx";

function presetAttachLabel(attach) {
  switch (attach) {
    case "required": return "Required";
    case "default": return "Default";
    default: return "Optional";
  }
}

export function NetworkStep({
  presets,
  selected,
  onChange,
  buildEgressPresets,
  buildEgressSelected,
  buildEgressOnChange,
  buildEgressDisabled,
  defaultBuildEgressPresets,
  ownersMayChangeBuildEgress,
  childEgressPresets,
  childEgressSelected,
  childEgressOnChange,
  hasBuildkit,
  hasAgenthiveAccess,
  isAdmin,
  capabilityNames,
  proxyMode = "off",
  proxyOn = false,
  noProxy = [],
  onProxyChange,
  proxyRestartPending = false,
  templateMode = false,
  modelWarning,
}) {
  const hasPresets = presets.length > 0;

  // Separate presets by attach mode
  const requiredPresets = presets.filter((p) => p.spec?.attach === "required" || p.attach === "required");
  const defaultPresets = presets.filter((p) => (p.spec?.attach || p.attach) === "default");
  const optionalPresets = presets.filter((p) => (p.spec?.attach || p.attach) === "optional");

  const togglePreset = (name, checked) => {
    if (checked) {
      onChange([...selected, name]);
    } else {
      onChange(selected.filter((n) => n !== name));
    }
  };

  const renderPresetRow = (preset) => {
    const name = preset.metadata?.name || preset.name;
    const displayName = preset.spec?.displayName || preset.displayName || name;
    const attach = preset.spec?.attach || preset.attach || "optional";
    const isRequired = attach === "required";
    const isInvalid = presetIsInvalid(preset);
    const isSelected = selected.includes(name);
    const summaries = summarizeEgressRules(preset.spec?.egress || preset.egress || []);
    const hasHosts = !!(preset.spec?.hosts || preset.hosts);

    const condition = presetCondition(preset);
    const invalidReason = isInvalid ? condition?.message || "Invalid" : null;

    return (
      <div
        key={name}
        className={`flex items-start gap-3 rounded-[10px] border px-3 py-2.5 ${
          isInvalid ? "border-red-500/30 opacity-60" : "border-border"
        }`}
      >
        <div className="mt-0.5">
          {isRequired ? (
            <Lock className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
          ) : isInvalid ? (
            <span className="inline-flex h-4 w-4 items-center justify-center rounded-full border border-red-500/50 text-[10px] text-red-400">!</span>
          ) : (
            <Checkbox
              checked={isSelected || isRequired}
              onCheckedChange={(checked) => !isRequired && togglePreset(name, checked)}
              disabled={isRequired || isInvalid}
            />
          )}
        </div>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5">
            <span className="text-[13px] font-semibold">{displayName}</span>
            <EgressPresetBadge attach={attach} />
            {hasHosts && <Pill className="border-violet-500/50 text-violet-400">Cilium</Pill>}
          </div>
          {isRequired && <p className="text-[11px] text-muted-foreground">Required by your admin</p>}
          {isInvalid && <p className="text-[11px] text-red-400">{invalidReason}</p>}
          {summaries.length > 0 && (
            <div className="mt-1 space-y-0.5">
              {summaries.map((line, i) => (
                <p key={i} className="text-[11px] text-muted-foreground">{line}</p>
              ))}
            </div>
          )}
        </div>
      </div>
    );
  };

  return (
    <div className="space-y-5">
      {proxyMode !== "off" && <EgressProxyFields mode={proxyMode} proxyOn={proxyOn} noProxy={noProxy} presets={presets} selected={selected} model={modelWarning} onChange={onProxyChange} />}
      <div className="mt-2 flex items-start gap-1.5 rounded-md border border-sky-500/30 bg-sky-500/[0.06] px-2.5 py-2 text-xs text-sky-300">
        <Info className="mt-px h-3.5 w-3.5 shrink-0" />
        <div><p className="font-semibold">Always allowed</p><p>DNS, the agent&apos;s own namespace, and the internal connections its capabilities need.</p>{capabilityNames.length > 0 && <p className="mt-0.5 text-muted-foreground">{capabilityNames.join(", ")}</p>}</div>
      </div>
      {templateMode && proxyMode !== "off" && <div className="rounded-md border border-sky-500/30 bg-sky-500/[0.06] px-2.5 py-2 text-xs text-sky-300">If your admin sets the proxy to Off or Required, that wins over this template.</div>}
      {proxyRestartPending && <div className="rounded-md border border-amber-500/40 bg-amber-500/[0.06] px-2.5 py-2 text-xs text-amber-300">Changing the proxy or skipped names needs an agent restart. Until then, the agent keeps its current network access.</div>}
      {/* Egress presets section */}
      {proxyMode === "off" && <div>
        <div className="mb-2 flex items-center gap-1.5 text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground">
          Egress presets
          {!hasPresets && <span className="font-normal normal-case tracking-normal text-muted-foreground/70">(none available)</span>}
        </div>
        {hasPresets ? (
          <div className="space-y-2">
            {requiredPresets.map(renderPresetRow)}
            {defaultPresets.map(renderPresetRow)}
            {optionalPresets.map(renderPresetRow)}
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">
            No egress presets configured. Your admin can create them on the Network page.
          </p>
        )}
      </div>}

      {/* Build egress section */}
      {proxyOn && hasBuildkit && <div className="rounded-md border border-sky-500/30 bg-sky-500/[0.06] px-2.5 py-2 text-xs text-sky-300"><p className="font-semibold">Build egress</p><p className="mt-0.5">Base images and <code>RUN</code> steps go through the proxy. Presets that open the internet directly do not apply to builds.</p></div>}
      {hasBuildkit && buildEgressPresets && buildEgressPresets.length > 0 && (
        <div>
          <div className="mb-2 flex items-center gap-1.5 text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground">
            Build egress
            {buildEgressDisabled && (
              <span className="font-normal normal-case tracking-normal text-muted-foreground/70">
                (fleet default)
              </span>
            )}
          </div>
          <p className="mb-2 text-[11px] text-muted-foreground">
            Agents with Docker build can reach these destinations through <code className="rounded bg-muted px-1 text-[11px]">RUN</code> steps.
          </p>
          <div className="space-y-2">
            {buildEgressPresets.map((preset) => {
              const name = preset.metadata?.name || preset.name;
              const displayName = preset.spec?.displayName || preset.displayName || name;
              const isSelected = buildEgressSelected?.includes(name) ?? false;
              const isDefault = defaultBuildEgressPresets?.includes(name) ?? false;
              const opensInternetDirectly = preset.opensInternetDirectly || preset.spec?.opensInternetDirectly;
              const notWithProxy = proxyOn && opensInternetDirectly;
              const summaries = summarizeEgressRules(preset.spec?.egress || preset.egress || []);

              return (
                <div
                  key={name}
                  className="flex items-start gap-3 rounded-[10px] border border-border px-3 py-2.5"
                >
                  <div className="mt-0.5">
                    <Checkbox
                      checked={isSelected}
                      onCheckedChange={(checked) => !buildEgressDisabled && !notWithProxy && buildEgressOnChange?.(checked ? [...buildEgressSelected, name] : buildEgressSelected.filter((n) => n !== name))}
                      disabled={buildEgressDisabled || notWithProxy}
                    />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                      <span className="text-[13px] font-semibold">{displayName}</span>
                      {notWithProxy && <Pill className="border-orange-500/50 text-orange-400">Not with the proxy</Pill>}
                      {isDefault && <Pill className="border-accent/50 text-accent">fleet default</Pill>}
                    </div>
                    {summaries.length > 0 && (
                      <div className="mt-1 space-y-0.5">
                        {summaries.map((line, i) => (
                          <p key={i} className="text-[11px] text-muted-foreground">{line}</p>
                        ))}
                      </div>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}

      {/* Children egress section */}
      {proxyOn && hasAgenthiveAccess && <div className="rounded-md border border-sky-500/30 bg-sky-500/[0.06] px-2.5 py-2 text-xs text-sky-300"><p className="font-semibold">Child agents</p><p className="mt-0.5">Agents this agent creates use the egress proxy too.</p></div>}
      {hasAgenthiveAccess && childEgressPresets && childEgressPresets.length > 0 && (
        <div>
          <div className="mb-2 flex items-center gap-1.5 text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground">
            Egress presets children may use
          </div>
          <p className="mb-2 text-[11px] text-muted-foreground">
            Child agents created by this agent can only use presets from this list.
          </p>
          <div className="space-y-2">
            {childEgressPresets.map((preset) => {
              const name = preset.metadata?.name || preset.name;
              const displayName = preset.spec?.displayName || preset.displayName || name;
              const isSelected = childEgressSelected?.includes(name) ?? false;
              const summaries = summarizeEgressRules(preset.spec?.egress || preset.egress || []);

              return (
                <div
                  key={name}
                  className="flex items-start gap-3 rounded-[10px] border border-border px-3 py-2.5"
                >
                  <div className="mt-0.5">
                    <Checkbox
                      checked={isSelected}
                      onCheckedChange={(checked) => childEgressOnChange?.(checked ? [...childEgressSelected, name] : childEgressSelected.filter((n) => n !== name))}
                    />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                      <span className="text-[13px] font-semibold">{displayName}</span>
                    </div>
                    {summaries.length > 0 && (
                      <div className="mt-1 space-y-0.5">
                        {summaries.map((line, i) => (
                          <p key={i} className="text-[11px] text-muted-foreground">{line}</p>
                        ))}
                      </div>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}
