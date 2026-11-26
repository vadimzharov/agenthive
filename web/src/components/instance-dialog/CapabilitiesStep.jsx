import React, { useState, useMemo } from "react";
import { Plus, Eye } from "lucide-react";
import { SchemaRenderer } from "../capabilities/SchemaRenderer";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { AddedPicker } from "./AddedPicker";
import { CapabilityView } from "./CapabilityView";
import { HintButton } from "./HintButton";
import { capabilityIdsForDisplay } from "./capabilityPayload.js";

function compatible(capability, agentType, mode) {
  const compatibility = capability.compatibility || {};
  return (compatibility.agentTypes || []).some((type) => type === "*" || type === agentType) &&
    (compatibility.modes || []).includes(mode);
}

function MiniHex({ label }) {
  return (
    <span
      className="flex h-9 w-8 shrink-0 items-center justify-center bg-accent text-[9px] font-bold text-accent-foreground"
      style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}
    >
      {label || "CAP"}
    </span>
  );
}

export function CapabilitiesStep({
  catalog = [],
  selected = {},
  onChange,
  agentType,
  mode,
  isAdmin,
  toolboxEnabled,
  credentials = [],
  buildkitIsolation,
}) {
  const [pickerOpen, setPickerOpen] = useState(false);
  const [viewCap, setViewCap] = useState(null);

  const compatibleCaps = useMemo(() =>
    catalog.filter((c) => compatible(c, agentType, mode)),
    [catalog, agentType, mode]
  );

  const addedIds = useMemo(() => new Set(capabilityIdsForDisplay(selected)), [selected]);
  const added = useMemo(() =>
    compatibleCaps.filter((c) => addedIds.has(c.id)),
    [compatibleCaps, addedIds]
  );

  const notAdded = useMemo(() =>
    compatibleCaps.filter((c) => !addedIds.has(c.id)),
    [compatibleCaps, addedIds]
  );

  const unavailable = useMemo(() =>
    catalog.filter((c) => !c.available && !Object.hasOwn(selected, c.id) && c.id !== "toolbox"),
    [catalog, selected]
  );

  const categories = useMemo(() => {
    const cats = new Set(catalog.map((c) => c.category).filter(Boolean));
    return [...cats].sort();
  }, [catalog]);

  // Why a capability can't be added right now, or "" if it can: the
  // catalog's own availability, then this form's toolbox and role.
  const blockedReason = (c) => {
    if (c.available === false) return c.unavailableReason || "Unavailable";
    if (c.requires?.toolbox && !toolboxEnabled) return "Requires the Toolbox (turned off on the Agent step)";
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
  }, [notAdded, unavailable, toolboxEnabled, isAdmin]);

  function handleAdd(item) {
    if (!item.available) return;
    const cap = catalog.find((c) => c.id === item.id);
    if (!cap) return;
    if (cap.requires?.adminOnly && !isAdmin) return;
    if (cap.requires?.toolbox && !toolboxEnabled) return;
    onChange({ ...selected, [item.id]: {} });
  }

  function updateSettings(id, key, value) {
    onChange({
      ...selected,
      [id]: { ...(selected[id] || {}), [key]: value },
    });
  }

  return (
    <div className="space-y-4">
      <div className="flex items-start justify-between gap-3">
        <div>
          <div className="flex items-center gap-1.5">
            <p className="text-sm font-semibold">Capabilities</p>
            <HintButton tip="caps" />
          </div>
          <p className="text-sm text-muted-foreground">Capabilities run alongside the agent. Add one to enable it and configure its settings.</p>
        </div>
        <Button type="button" variant="secondary" size="sm" onClick={() => setPickerOpen(true)}>
          <Plus className="mr-1 h-3.5 w-3.5" /> Add capability
        </Button>
      </div>

      {added.length === 0 && <Card className="p-5 text-center text-sm text-muted-foreground">No capabilities added yet.</Card>}
      <div className="space-y-3">
        {added.map((capability) => {
          const builtIn = (capability.compatibility?.builtInFor || []).includes(agentType);
          const requiresToolbox = capability.requires?.toolbox;
          const isBuildkit = capability.id === "buildkit";
          return (
            <Card key={capability.id} className="p-4">
              <div className="flex items-start gap-3">
                <MiniHex label={capability.hiveLabel || capability.abbr} />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h4 className="text-sm font-semibold">{capability.displayName}</h4>
                    {builtIn && <span className="rounded-full border border-border px-2 py-0.5 text-[10px] text-muted-foreground">Built in</span>}
                    {capability.tier && <span className="rounded-full border border-border px-2 py-0.5 text-[10px] text-muted-foreground">{capability.tier}</span>}
                    {requiresToolbox && !toolboxEnabled && <span className="rounded-full border border-destructive/40 px-2 py-0.5 text-[10px] text-destructive">Requires Toolbox</span>}
                  </div>
                  <p className="mt-1 text-xs text-muted-foreground">{capability.summary}</p>
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  <Button type="button" variant="ghost" size="sm" onClick={() => setViewCap(capability)} title="View">
                    <Eye className="h-3.5 w-3.5" />
                  </Button>
                  {!builtIn && <Button type="button" variant="ghost" size="sm" onClick={() => {
                    const next = { ...selected };
                    delete next[capability.id];
                    onChange(next);
                  }}>Remove</Button>}
                </div>
              </div>
              {requiresToolbox && !toolboxEnabled && <p className="mt-3 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">This capability needs the Toolbox, which is turned off. Enable the Toolbox or remove this capability.</p>}
              {isBuildkit && buildkitIsolation === "privileged" && <p className="mt-3 rounded-md border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-300">buildkitd runs privileged (fleet buildkit isolation setting): anyone controlling this agent&apos;s builds can gain root on the node.</p>}
              {capability.settings?.length > 0 && <div className="mt-4"><SchemaRenderer schema={capability.settings} values={selected[capability.id] || {}} credentials={credentials} disabled={!capability.available || (capability.requires?.adminOnly && !isAdmin)} onChange={(key, value) => updateSettings(capability.id, key, value)} /></div>}
            </Card>
          );
        })}
      </div>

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
          if (viewCap) {
            onChange({ ...selected, [viewCap.id]: {} });
            setViewCap(null);
          }
        }}
      />
    </div>
  );
}
