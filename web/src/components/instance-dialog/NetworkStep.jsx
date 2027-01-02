import React from "react";
import { Info } from "lucide-react";
import { Checkbox } from "../ui/checkbox";
import { Pill } from "./DialogStepper";
import { summarizeEgressRules } from "../network/egressRuleSummary";
import { EgressProxyFields } from "../network/EgressProxyFields.jsx";

export function NetworkStep({
  presets,
  selected,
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
  templateMode = false,
  modelWarning,
  showPresets = true,
  restricted = false,
  noInternet = false,
}) {
  return (
    <div className="space-y-5">
      <EgressProxyFields mode={proxyMode} proxyOn={proxyOn} noProxy={noProxy} presets={presets} selected={selected} model={modelWarning} noInternet={noInternet} showPresets={showPresets} onChange={onProxyChange} />
      {templateMode && proxyMode !== "off" && <div className="rounded-md border border-sky-500/30 bg-sky-500/[0.06] px-2.5 py-2 text-xs text-sky-300">If your admin sets the proxy to Off or Required, that wins over this template.</div>}
      {(restricted || proxyOn) && <div className="mt-2 flex items-start gap-1.5 rounded-md border border-sky-500/30 bg-sky-500/[0.06] px-2.5 py-2 text-xs text-sky-300">
        <Info className="mt-px h-3.5 w-3.5 shrink-0" />
        <div><p className="font-semibold">Always allowed</p><p>DNS, the agent&apos;s own namespace, and the internal connections its capabilities need.</p>{capabilityNames.length > 0 && <p className="mt-0.5 text-muted-foreground">{capabilityNames.join(", ")}</p>}</div>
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
