import React, { useState, useMemo, useEffect } from "react";
import { settingValue } from "../capabilities/schemaDefaults.js";
import { Plus, TriangleAlert } from "lucide-react";
import { SchemaRenderer } from "../capabilities/SchemaRenderer";
import { Button } from "../ui/button";
import { AddedPicker } from "./AddedPicker";
import { CapabilityView } from "./CapabilityView";
import { HintButton } from "./HintButton";
import { capabilityIdsForDisplay } from "./capabilityPayload.js";
import { isOfferable } from "./capabilityCompat.js";
import { Pill } from "./DialogStepper";
import { cn } from "../../lib/utils";
import { CapabilitySecurityNotes } from "./CapabilitySecurityNotes.js";
import { api } from "../../lib/api";
import { withDefaultSurfaceAuth } from "../../lib/surfaceAuth.js";
import { childCounts } from "../../lib/agenthiveAccess.js";
import { AgentHiveChildrenSettings } from "../capabilities/AgentHiveChildrenSettings.jsx";
import { missingToolReason } from "./toolboxCompatibility.js";
import { missingEnvCredentialKeys, requiredEnvCredentialKeys } from "./requiredEnvKeys.js";
import { initialCapabilitySettings } from "./capabilityDefaults.js";
import { toolsDeliveryDefault } from "./toolboxDelivery.js";

const HEX_CLIP = "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)";

export function MiniHex({ label, bad }) {
  return (
    <span className="relative h-[39px] w-[34px] shrink-0">
      <span
        className="flex h-full w-full items-center justify-center bg-accent text-[9px] font-extrabold text-accent-foreground"
        style={{ clipPath: HEX_CLIP }}
      >
        {label || "CAP"}
      </span>
      {bad && <span className="absolute -right-1 -top-1 grid h-3.5 w-3.5 place-items-center rounded-full bg-red-500 text-[9px] font-bold text-white">!</span>}
    </span>
  );
}

// The few tags a row shows (mockup 02-capabilities.png).
export function capabilityTags(capability) {
  const tags = [];
  const modes = capability.compatibility?.modes || [];
  if (modes.length === 1) tags.push({ label: `${modes[0]} only` });
  if (capability.requires?.toolbox) tags.push({ label: "needs toolbox" });
  if (capability.requires?.adminOnly) tags.push({ label: "admin" });
  if (capability.podSecurity && capability.podSecurity !== "restricted") tags.push({ label: `psa ${capability.podSecurity}`, accent: true });
  if (capability.skill) tags.push({ label: "+ skill" });
  return tags;
}

export function CapabilitiesStep({
  catalog = [],
  selected = {},
  onChange,
  agentType,
  mode,
  isAdmin,
  toolboxEnabled,
  toolboxImage,
  defaultToolsDeliveryMode,
  credentials = [],
  envCredentialIds = [],
  buildkitIsolation,
  renderConfig,
  configSummary,
  isChild = false,
  instanceId,
  hideHostFields = false,
  templateOwner,
  domain = "",
  surfaceAuthDefault = "password",
  surfaceAuthAvailable = false,
  surfaceAuthReason = "",
  applySurfaceAuthDefault = false,
}) {
  const [pickerOpen, setPickerOpen] = useState(false);
  // The row whose settings are open (mockup: Configure / Done).
  const [openId, setOpenId] = useState(null);
  const [viewCap, setViewCap] = useState(null);
  const [activeChildren, setActiveChildren] = useState(null);
  useEffect(() => {
    if (!instanceId || !selected["agenthive-access"]) { setActiveChildren(null); return; }
    let live = true;
    api.listInstances({ parent: instanceId }).then((list) => {
      if (live) setActiveChildren(childCounts(list || [], selected["agenthive-access"]?.maxChildren).active);
    }).catch(() => { if (live) setActiveChildren(null); });
    return () => { live = false; };
  }, [instanceId, selected["agenthive-access"]?.maxChildren, !!selected["agenthive-access"]]);

  useEffect(() => {
    if (!applySurfaceAuthDefault) return;
    const next = withDefaultSurfaceAuth(selected, catalog, surfaceAuthDefault, surfaceAuthAvailable);
    if (JSON.stringify(next) !== JSON.stringify(selected)) onChange?.(next);
  }, [applySurfaceAuthDefault, catalog, onChange, selected, surfaceAuthDefault, surfaceAuthAvailable]);

  const addedIds = useMemo(() => new Set(capabilityIdsForDisplay(selected)), [selected]);
  const added = useMemo(() =>
    catalog.filter((c) => addedIds.has(c.id)),
    [catalog, addedIds]
  );
  const missingCredentialKeys = missingEnvCredentialKeys(requiredEnvCredentialKeys(selected, catalog), envCredentialIds, credentials);
  const missingByCapability = new Set(missingCredentialKeys.map(({ capabilityId }) => capabilityId));

  const notAdded = useMemo(() =>
    catalog.filter((c) => isOfferable(c, agentType, mode) && !addedIds.has(c.id) && !(isChild && c.id === "agenthive-access")),
    [catalog, agentType, mode, addedIds, isChild]
  );

  const unavailable = useMemo(() =>
    catalog.filter((c) => !c.available && !notAdded.includes(c) && !Object.hasOwn(selected, c.id) && c.id !== "toolbox" && !(isChild && c.id === "agenthive-access")),
    [catalog, notAdded, selected, isChild]
  );

  const categories = useMemo(() => {
    const cats = new Set(catalog.map((c) => c.category).filter(Boolean));
    return [...cats].sort();
  }, [catalog]);

  // Why a capability can't be added right now, or "" if it can: the
  // catalog's own availability, then this form's toolbox and role.
  const blockedReason = (c) => {
    if (c.available === false) return c.unavailableReason || "Unavailable";
    if (c.requires?.toolbox && !toolboxEnabled) return "Needs the Toolbox: add it first";
    const toolsReason = missingToolReason(c, toolboxImage);
    if (toolsReason) return toolsReason;
    if (c.requires?.adminOnly && !isAdmin) return "Only an admin can add this";
    return "";
  };

  const pickerItems = useMemo(() => {
    const items = notAdded.map((c) => ({
      id: c.id,
      name: c.displayName,
      displayName: c.displayName,
      summary: c.summary,
      category: c.category,
      hiveLabel: c.hiveLabel,
      abbr: c.abbr,
      available: !blockedReason(c),
      unavailableReason: blockedReason(c),
      tier: c.tier,
      source: c.source,
    }));
    if (unavailable.length > 0) {
      items.push(...unavailable.map((c) => ({
        id: c.id,
        name: c.displayName,
        displayName: c.displayName,
        summary: c.summary,
        category: c.category,
        hiveLabel: c.hiveLabel,
        abbr: c.abbr,
        available: false,
        unavailableReason: c.unavailableReason || "Unavailable",
        tier: c.tier,
        source: c.source,
      })));
    }
    return items;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [notAdded, unavailable, toolboxEnabled, toolboxImage, isAdmin]);

  const deliveryDefault = defaultToolsDeliveryMode || toolsDeliveryDefault(catalog);

  function handleAdd(item) {
    if (isChild && item.id === "agenthive-access") return;
    if (!item.available) return;
    const cap = catalog.find((c) => c.id === item.id);
    if (!cap) return;
    if (cap.requires?.adminOnly && !isAdmin) return;
    if (cap.requires?.toolbox && !toolboxEnabled) return;
    if (missingToolReason(cap, toolboxImage)) return;
    // Mutual exclusion: browser and browser-headless conflict.
    const conflicts = cap.compatibility?.conflictsWith;
    if (conflicts) {
      const conflictingId = conflicts.find((id) => Object.hasOwn(selected, id));
      if (conflictingId) {
        const next = { ...selected };
        delete next[conflictingId];
        onChange({ ...next, [item.id]: initialCapabilitySettings(cap, domain) });
        setPickerOpen(false);
        setOpenId(item.id);
        return;
      }
    }
    // The Toolbox keeps the delivery default the old Agent-step checkbox set.
    onChange({ ...selected, [item.id]: item.id === "toolbox" ? { delivery: deliveryDefault } : initialCapabilitySettings(cap, domain) });
    // Adding opens the new capability's settings in place.
    setPickerOpen(false);
    setOpenId(item.id);
  }

  function updateSettings(id, key, value) {
    onChange({
      ...selected,
      [id]: { ...(selected[id] || {}), [key]: value },
    });
  }

  function remove(id) {
    const next = { ...selected };
    delete next[id];
    onChange(next);
    if (openId === id) setOpenId(null);
  }

  return (
    <div>
      <CapabilitySecurityNotes />
      <div className="mb-2.5 mt-1.5 flex items-center gap-2.5">
        <b className="text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground">Added · {added.length}</b>
        <HintButton tip="caps" />
        <Button type="button" variant="secondary" size="sm" className="ml-auto" onClick={() => setPickerOpen(true)}>
          <Plus className="mr-1 h-3.5 w-3.5" /> Add capability
        </Button>
      </div>

      {added.length === 0 && (
        <p className="mb-4 rounded-[10px] border border-dashed border-border px-4 py-5 text-center text-[13px] text-muted-foreground">
          No capabilities yet. <b className="font-semibold text-foreground">Add capability</b> picks one from the catalog.
        </p>
      )}
      <div className="mb-4 flex flex-col gap-2">
        {added.filter((cap) => !(isChild && cap.id === "agenthive-access")).map((capability) => {
          const builtIn = (capability.compatibility?.builtInFor || []).includes(agentType);
          const needsToolbox = capability.requires?.toolbox && !toolboxEnabled;
          const missingTools = missingToolReason(capability, toolboxImage);
          const missingKeys = missingCredentialKeys.filter(({ capabilityId }) => capabilityId === capability.id).map(({ key }) => key);
          const needsEnvCredentials = missingByCapability.has(capability.id);
          const isBuildkit = capability.id === "buildkit";
          const custom = renderConfig?.(capability.id);
          const hasConfig = !!custom || capability.settings?.length > 0;
          const isOpen = openId === capability.id && hasConfig;
          const summary = configSummary?.(capability.id) || capability.summary;
          return (
            <div
              key={capability.id}
              className={cn(
                "rounded-[10px] border bg-background",
                needsToolbox || missingTools || needsEnvCredentials ? "border-red-500/60" : isOpen ? "border-accent/60" : "border-border"
              )}
            >
              <div className="flex flex-wrap items-center gap-2.5 px-2.5 py-2 sm:flex-nowrap">
                <MiniHex label={capability.hiveLabel || capability.abbr} bad={needsToolbox || !!missingTools || needsEnvCredentials} />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[13px] font-semibold">{capability.displayName}</span>
                    {builtIn && <Pill>built in</Pill>}
                    {capabilityTags(capability).map((tag) => (
                      <Pill key={tag.label} className={tag.accent ? "border-accent/50 text-accent" : ""}>{tag.label}</Pill>
                    ))}
                  </div>
                  {needsToolbox ? (
                    <p className="flex items-center gap-1 text-[11.5px] text-red-400"><TriangleAlert className="h-3 w-3" /> Needs the toolbox, which is removed</p>
                  ) : missingTools ? (
                    <p className="flex items-center gap-1 text-[11.5px] text-red-400"><TriangleAlert className="h-3 w-3" /> {missingTools}</p>
                  ) : needsEnvCredentials ? (
                    <p className="flex flex-wrap items-center gap-x-1 gap-y-0.5 text-[11.5px] text-red-400"><TriangleAlert className="h-3 w-3" /> Needs env credential keys: {missingKeys.join(", ")}{capability.docs && <a href={capability.docs} target="_blank" rel="noopener noreferrer" className="ml-1 underline underline-offset-2" onClick={(event) => event.stopPropagation()}>How to set this up</a>}</p>
                  ) : (
                    <p className="truncate text-[11.5px] text-muted-foreground">{summary}</p>
                  )}
                  {!needsToolbox && !missingTools && !needsEnvCredentials && capability.requires?.envCredentialKeys?.length > 0 && <p className="mt-0.5 text-[10.5px] text-muted-foreground">Requires env credential keys: {capability.requires.envCredentialKeys.join(", ")}{capability.docs && <a href={capability.docs} target="_blank" rel="noopener noreferrer" className="ml-1 underline underline-offset-2" onClick={(event) => event.stopPropagation()}>How to set this up</a>}</p>}
                  {capability.id === "agenthive-access" && (() => { const maxChildren = settingValue(capability.settings?.find((setting) => setting.key === "maxChildren") || { key: "maxChildren", default: 3 }, selected[capability.id] || {}, true) ?? 3; return <p className="text-[11px] text-muted-foreground">Max concurrent children: {maxChildren}{activeChildren !== null && ` · Active children: ${activeChildren} of ${maxChildren}`}{activeChildren !== null && activeChildren >= maxChildren && <span className="ml-1 text-amber-400">Limit reached; the server will reject another child.</span>}</p>; })()}
                </div>
                <div className="flex w-full shrink-0 items-center justify-end gap-1 sm:w-auto">
                  <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" onClick={() => setViewCap(capability)}>View</Button>
                  {hasConfig && (
                    <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" onClick={() => setOpenId(isOpen ? null : capability.id)}>
                      {isOpen ? "Done" : "Configure"}
                    </Button>
                  )}
                  {!builtIn && <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" onClick={() => remove(capability.id)}>Remove</Button>}
                </div>
              </div>
              {isBuildkit && buildkitIsolation === "privileged" && (
                <p className="mx-3 mb-2 rounded-md border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-300">buildkitd runs privileged (fleet buildkit isolation setting): anyone controlling this agent&apos;s builds can gain root on the node.</p>
              )}
              {isOpen && (
                <div className="border-t border-border px-3.5 pb-1 pt-3">
                  {custom || <>
                    <SchemaRenderer schema={capability.settings?.filter((setting) => setting.key !== "children" && (setting.key !== "inheritAgentConfig" || ["claude", "codex", "pi", "opencode"].includes(agentType)))} values={selected[capability.id] || {}} onSurfaceAuthDefault={surfaceAuthDefault} surfaceAuthAvailable={surfaceAuthAvailable} surfaceAuthReason={surfaceAuthReason} capabilityId={capability.id} showDefaults credentials={credentials} hideHostFields={hideHostFields} disabled={!capability.available || (capability.requires?.adminOnly && !isAdmin)} onChange={(key, value) => updateSettings(capability.id, key, value)} />
                    {capability.id === "code-server" && selected[capability.id]?.inheritAgentConfig === true && <p className="mt-2 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-200">IDE users can access the agent’s credentials and configuration. Keep the IDE password private.</p>}
                    {capability.id === "agenthive-access" && <AgentHiveChildrenSettings values={selected[capability.id] || {}} disabled={!capability.available} owner={templateOwner} onChange={(key, value) => updateSettings(capability.id, key, value)} />}
                  </>}
                  <div className="h-3" />
                </div>
              )}
            </div>
          );
        })}
      </div>
      <p className="text-xs text-muted-foreground">
        The catalog has {catalog.length} {catalog.length === 1 ? "entry" : "entries"}. It opens as a searchable picker instead of being listed here.
      </p>

      <AddedPicker
        open={pickerOpen}
        onOpenChange={setPickerOpen}
        title="Add a capability"
        items={pickerItems}
        categories={categories}
        onAdd={handleAdd}
        searchPlaceholder="Search capabilities…"
        emptyText="No capabilities match."
      />

      <CapabilityView
        open={!!viewCap}
        onOpenChange={(open) => !open && setViewCap(null)}
        capability={viewCap}
        onAdd={() => {
          if (viewCap && !blockedReason(viewCap)) {
            onChange({ ...selected, [viewCap.id]: initialCapabilitySettings(viewCap, domain) });
            setViewCap(null);
          }
        }}
      />
    </div>
  );
}
