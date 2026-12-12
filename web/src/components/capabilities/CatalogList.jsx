import React, { useEffect, useMemo, useState } from "react";
import { ChevronRight, Search } from "lucide-react";
import { api } from "../../lib/api";
import { Card } from "../ui/card";
import { Input } from "../ui/input";
import { statusPillInfo } from "./statusPill.js";
import { NamespaceDefaultsDialog } from "./NamespaceDefaultsDialog";

const CATEGORIES = ["Dev tools", "Build & ship", "Kubernetes"];

export function capabilityIdsOf(instance) {
  const spec = instance?.spec || {};
  if (spec.capabilities && typeof spec.capabilities === "object") {
    return Object.entries(spec.capabilities).filter(([, settings]) => settings != null).map(([id]) => id);
  }
  return [];
}

function Chip({ children, className = "" }) {
  return <span className={`inline-flex rounded-full border border-border px-2 py-0.5 text-[10px] font-medium capitalize text-muted-foreground ${className}`}>{children}</span>;
}

function CatalogHex({ label }) {
  return <span className="flex h-10 w-9 shrink-0 items-center justify-center bg-accent text-[9px] font-bold text-accent-foreground" style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}>{label || "CAP"}</span>;
}

export function CatalogList({ instances = [], onSelect, isAdmin }) {
  const [capabilities, setCapabilities] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [tier, setTier] = useState("all");
  const [source, setSource] = useState("any");
  const [attentionOnly, setAttentionOnly] = useState(false);
  const [nsDialogOpen, setNsDialogOpen] = useState(false);

  useEffect(() => {
    api.getCapabilities().then(setCapabilities).catch((err) => setError(err.message)).finally(() => setLoading(false));
  }, []);

  const counts = useMemo(() => {
    const result = new Map();
    for (const instance of instances) for (const id of capabilityIdsOf(instance)) result.set(id, (result.get(id) || 0) + 1);
    return result;
  }, [instances]);
  const attentionCount = useMemo(() => capabilities.filter((c) => {
    const ds = c.definitionStatus;
    return (ds && (!ds.valid || ds.newerBuiltInAvailable)) || c.skill?.newerBuiltInAvailable;
  }).length, [capabilities]);
  // Known categories first, in their order, then any other category a
  // capability declares (agenthive-access is "Orchestration"), so no
  // capability is left off the page.
  const categories = useMemo(() => [
    ...CATEGORIES,
    ...[...new Set(capabilities.map((c) => c.category).filter((c) => c && !CATEGORIES.includes(c)))].sort(),
  ], [capabilities]);
  const filtered = useMemo(() => capabilities.filter((capability) => {
    const text = `${capability.displayName} ${capability.id} ${capability.summary} ${capability.category}`.toLowerCase();
    const needsAttention = (capability.tier === "extension" && capability.definitionStatus && (!capability.definitionStatus.valid || capability.definitionStatus.newerBuiltInAvailable)) || capability.skill?.newerBuiltInAvailable;
    return (!query || text.includes(query.toLowerCase())) && (tier === "all" || capability.tier === tier) &&
      (source === "any" || capability.source === (source === "builtin" ? "builtin" : "custom")) &&
      (!attentionOnly || needsAttention);
  }), [capabilities, query, tier, source, attentionOnly]);

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 className="text-base font-semibold">Capability catalog</h3>
          <p className="mt-1 text-sm text-muted-foreground">Browse and configure the capabilities available to agents.</p>
        </div>
        <div className="flex items-center gap-2">
          {isAdmin && <button type="button" onClick={() => setNsDialogOpen(true)} className="rounded-md border border-border px-3 py-2 text-xs text-foreground">Namespace defaults</button>}
          <button type="button" disabled className="rounded-md border border-border px-3 py-2 text-xs text-muted-foreground opacity-60">New capability <Chip>#192</Chip></button>
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[200px] flex-1 sm:max-w-xs"><Search className="absolute left-3 top-2.5 h-4 w-4 text-muted-foreground"/><Input className="pl-9" value={query} onChange={(event) => setQuery(event.target.value)} placeholder="Search capabilities"/></div>
        <select aria-label="Tier filter" className="h-9 rounded-md border border-border bg-background px-3 text-sm" value={tier} onChange={(event) => setTier(event.target.value)}><option value="all">All tiers</option><option value="core">Core</option><option value="extension">Extensions</option></select>
        <select aria-label="Source filter" className="h-9 rounded-md border border-border bg-background px-3 text-sm" value={source} onChange={(event) => setSource(event.target.value)}><option value="any">Any source</option><option value="builtin">Built-in</option><option value="custom">Custom</option></select>
        <button type="button" onClick={() => setAttentionOnly((value) => !value)} aria-pressed={attentionOnly} className={`rounded-md border px-3 py-2 text-xs ${attentionOnly ? "border-accent text-accent" : "border-border text-muted-foreground"}`}>Needs attention <span className="ml-1 rounded-full bg-muted px-1.5">{attentionCount}</span></button>
      </div>
      {error && <p className="text-sm text-destructive">Failed to load capabilities: {error}</p>}
      {loading ? <p className="py-5 text-sm text-muted-foreground">Loading…</p> : categories.map((category) => {
        const group = filtered.filter((capability) => capability.category === category);
        if (group.length === 0) return null;
        return <section key={category} className="space-y-2"><h4 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">{category}</h4>
          <Card className="divide-y divide-border overflow-hidden">{group.map((capability) => {
            const count = counts.get(capability.id) || 0;
            const inUse = count > 0;
            const defStatus = capability.definitionStatus;
            const coreSkillStatus = capability.skill?.edited || capability.skill?.newerBuiltInAvailable ? capability.skill : null;
            const pill = statusPillInfo(capability.tier === "core" ? coreSkillStatus : defStatus, inUse, count);
            return (
              <button key={capability.id} type="button" onClick={() => onSelect(capability.id)} className="flex w-full items-center gap-3 p-4 text-left transition-colors hover:bg-muted/40">
                <CatalogHex label={capability.hiveLabel}/>
                <span className="min-w-0 flex-1"><span className="flex flex-wrap items-center gap-2"><span className="font-semibold">{capability.displayName}</span><Chip>{capability.tier}</Chip><Chip>{capability.source}</Chip></span><span className="mt-1 block text-sm text-muted-foreground">{capability.summary}</span></span>
                <span className="hidden whitespace-nowrap text-xs text-muted-foreground sm:block">Used by {count} {count === 1 ? "agent" : "agents"}</span>
                <Chip className={pill.className}>{pill.label}</Chip><ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground"/>
              </button>
            );
          })}</Card></section>;
      })}
      {!loading && filtered.length === 0 && !error && <p className="rounded-md border border-border p-6 text-center text-sm text-muted-foreground">No capabilities match these filters.</p>}
      <NamespaceDefaultsDialog open={nsDialogOpen} onClose={() => setNsDialogOpen(false)} capabilities={capabilities} instances={instances} />
    </div>
  );
}
