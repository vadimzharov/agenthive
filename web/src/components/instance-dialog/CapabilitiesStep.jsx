import React from "react";
import { SchemaRenderer } from "../capabilities/SchemaRenderer";
import { Button } from "../ui/button";
import { Card } from "../ui/card";

function compatible(capability, agentType, mode) {
  const compatibility = capability.compatibility || {};
  return (compatibility.agentTypes || []).some((type) => type === "*" || type === agentType) &&
    (compatibility.modes || []).includes(mode);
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
  const available = catalog.filter((capability) => compatible(capability, agentType, mode) && capability.id !== "toolbox");
  const added = available.filter((capability) => Object.hasOwn(selected, capability.id));
  const notAdded = available.filter((capability) => !Object.hasOwn(selected, capability.id));
  const unavailable = catalog.filter((capability) => !capability.available && !Object.hasOwn(selected, capability.id) && capability.id !== "toolbox");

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
          <p className="text-sm text-muted-foreground">Capabilities run alongside the agent. Add one to enable it and configure its settings.</p>
        </div>
        <details className="relative shrink-0">
          <summary className="list-none"><Button type="button" variant="secondary" size="sm">Add</Button></summary>
          <div className="absolute right-0 z-20 mt-1 max-h-80 w-72 overflow-y-auto rounded-md border border-border bg-popover p-1 shadow-lg">
            {notAdded.map((capability) => (
              <button key={capability.id} type="button" className="block w-full rounded px-3 py-2 text-left hover:bg-muted" disabled={!capability.available || (capability.requires?.adminOnly && !isAdmin) || (capability.requires?.toolbox && !toolboxEnabled)} onClick={(event) => {
                event.currentTarget.closest("details")?.removeAttribute("open");
                onChange({ ...selected, [capability.id]: {} });
              }}>
                <span className="block text-sm font-medium">{capability.displayName}</span>
                <span className="block text-xs text-muted-foreground">{capability.summary}</span>
                {!capability.available && <span className="block text-xs text-destructive">{capability.unavailableReason}</span>}
                {capability.requires?.adminOnly && !isAdmin && <span className="block text-xs text-muted-foreground">Admin only</span>}
                {capability.requires?.toolbox && !toolboxEnabled && <span className="block text-xs text-muted-foreground">Requires the Toolbox</span>}
              </button>
            ))}
            {notAdded.length === 0 && <p className="px-3 py-2 text-xs text-muted-foreground">All compatible capabilities are added.</p>}
            {unavailable.length > 0 && <div className="mt-1 border-t border-border pt-1">
              <p className="px-3 py-1 text-xs font-semibold text-muted-foreground">Unavailable</p>
              {unavailable.map((capability) => <div key={capability.id} className="px-3 py-2 text-xs text-muted-foreground"><span className="font-medium">{capability.displayName}</span><span className="block">{capability.unavailableReason || "Unavailable"}</span></div>)}
            </div>}
          </div>
        </details>
      </div>

      {added.length === 0 && <Card className="p-5 text-center text-sm text-muted-foreground">No capabilities added yet.</Card>}
      <div className="space-y-3">
        {added.map((capability) => {
          const builtIn = (capability.compatibility?.builtInFor || []).includes(agentType);
          const requiresToolbox = capability.requires?.toolbox;
          const isBuildkit = capability.id === "buildkit";
          return (
            <Card key={capability.id} className="p-4">
              <div className="flex items-start justify-between gap-3">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <h4 className="text-sm font-semibold">{capability.displayName}</h4>
                    {builtIn && <span className="rounded-full border border-border px-2 py-0.5 text-[10px] text-muted-foreground">Built in</span>}
                    {requiresToolbox && !toolboxEnabled && <span className="rounded-full border border-destructive/40 px-2 py-0.5 text-[10px] text-destructive">Requires Toolbox</span>}
                  </div>
                  <p className="mt-1 text-xs text-muted-foreground">{capability.summary}</p>
                </div>
                {!builtIn && <Button type="button" variant="ghost" size="sm" onClick={() => {
                  const next = { ...selected };
                  delete next[capability.id];
                  onChange(next);
                }}>Remove</Button>}
              </div>
              {requiresToolbox && !toolboxEnabled && <p className="mt-3 rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">This capability needs the Toolbox, which is turned off. Enable the Toolbox or remove this capability.</p>}
              {isBuildkit && buildkitIsolation === "privileged" && <p className="mt-3 rounded-md border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-300">buildkitd runs privileged (fleet buildkit isolation setting): anyone controlling this agent&apos;s builds can gain root on the node.</p>}
              {capability.settings?.length > 0 && <div className="mt-4"><SchemaRenderer schema={capability.settings} values={selected[capability.id] || {}} credentials={credentials} disabled={!capability.available || (capability.requires?.adminOnly && !isAdmin)} onChange={(key, value) => updateSettings(capability.id, key, value)} /></div>}
            </Card>
          );
        })}
      </div>
    </div>
  );
}
