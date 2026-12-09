import React, { useEffect, useState, useMemo } from "react";
import * as Popover from "@radix-ui/react-popover";
import { ChevronDown, X, Search, Check } from "lucide-react";
import { cn } from "../lib/utils";
import { tagCounts, tagCategory } from "../lib/tagFilter.js";
import { cachedDefinition } from "../lib/agentDefinitions.js";
import { effectiveOwner } from "../lib/owner.js";
import { api } from "../lib/api";

// Capability display names (`cap:<id>` tags), loaded once per page load.
let capabilityNames = null;
let capabilityNamesPromise = null;
function loadCapabilityNames() {
  if (!capabilityNamesPromise) {
    capabilityNamesPromise = api.getCapabilities()
      .then((list) => { capabilityNames = new Map((list || []).map((c) => [c.id, c.displayName || c.id])); return capabilityNames; })
      .catch(() => { capabilityNamesPromise = null; return null; });
  }
  return capabilityNamesPromise;
}

function triggerLabel(name, selectedLabels, count) {
  if (count === 0) return "All " + name;
  return count === 1 ? selectedLabels[0] : count + " selected";
}

function MultiSelectList({ name, options, selected, onChange, disabled }) {
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState("");
  const filtered = useMemo(
    () => options.filter((o) => o.label.toLowerCase().includes(search.toLowerCase())),
    [options, search],
  );
  const toggle = (value) => {
    if (selected.includes(value)) onChange(selected.filter((v) => v !== value));
    else onChange([...selected, value]);
  };
  const count = selected.length;
  const selectedLabels = useMemo(
    () => selected.map((v) => options.find((o) => o.value === v)?.label ?? v),
    [selected, options],
  );

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger asChild>
        <button
          type="button"
          disabled={disabled}
          aria-expanded={open}
          aria-haspopup="listbox"
          className={cn(
            "w-full flex items-center justify-between gap-1 rounded-md border px-2 py-1.5 text-xs transition-colors",
            disabled ? "border-border text-muted-foreground cursor-not-allowed opacity-50"
              : count > 0
                ? "border-primary bg-primary/10 text-primary"
                : "border-border text-muted-foreground hover:bg-muted",
          )}
        >
          {triggerLabel(name, selectedLabels, count)}
          <ChevronDown className="h-3 w-3 opacity-50 shrink-0" />
        </button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          side="bottom"
          align="start"
          sideOffset={4}
          className="z-50 w-64 rounded-md border border-border bg-card p-2 shadow-md"
        >
          {options.length > 3 && (
            <div className="relative mb-2">
              <Search className="absolute left-2 top-1.5 h-3.5 w-3.5 text-muted-foreground" />
              <input
                type="text"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search…"
                className="w-full rounded border border-border bg-background pl-7 pr-2 py-1 text-xs"
              />
            </div>
          )}
          <div className="max-h-48 overflow-y-auto space-y-0.5" role="listbox" aria-label={name}>
            {filtered.length === 0 ? (
              <div className="text-xs text-muted-foreground px-2 py-1">None</div>
            ) : (
              filtered.map((option) => (
                <button
                  key={option.value}
                  type="button"
                  role="option"
                  aria-checked={selected.includes(option.value)}
                  onClick={() => toggle(option.value)}
                  className="flex w-full items-center gap-2 rounded-sm px-2 py-1 text-xs hover:bg-muted cursor-pointer"
                >
                  <span className="flex h-4 w-4 items-center justify-center border border-border rounded-sm shrink-0">
                    {selected.includes(option.value) && <Check className="h-3 w-3" />}
                  </span>
                  <span className="flex-1 text-left truncate">{option.label}</span>
                  <span className="text-muted-foreground tabular-nums">{option.count}</span>
                </button>
              ))
            )}
          </div>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

export function TagFilterBar({ instances, allInstances = instances, selected, onChange, query, onQueryChange, ownerFilter, onOwnerFilterChange, ownerFilteringEnabled, uniqueOwners, user }) {
  const [capNames, setCapNames] = useState(capabilityNames);
  useEffect(() => {
    if (capNames) return undefined;
    let cancelled = false;
    loadCapabilityNames().then((names) => { if (!cancelled && names) setCapNames(names); });
    return () => { cancelled = true; };
  }, [capNames]);
  const counts = tagCounts(instances);
  const namesById = new Map(allInstances.map((instance) => [instance.spec.id, instance.spec.name]));

  const chipLabel = (tag) => {
    if (tag.startsWith("cap:")) {
      const id = tag.slice("cap:".length);
      return capNames?.get(id) || id;
    }
    if (tag.startsWith("type:")) {
      const agentType = tag.slice("type:".length);
      const def = cachedDefinition(agentType);
      return "Type: " + (def?.displayName || agentType);
    }
    if (tag.startsWith("parent:")) {
      const id = tag.slice("parent:".length);
      return "parent:" + (namesById.get(id) || id);
    }
    return tag;
  };

  // Build categorized options
  const capOptions = useMemo(() => {
    return counts.filter(([t]) => t.startsWith("cap:"))
      .map(([tag, count]) => ({
        value: tag,
        label: tag, // will be overridden by catalog name below
        count,
      }));
  }, [counts]);

  // Enrich capability labels with display names from the catalog
  const enrichedCapOptions = useMemo(() => {
    return capOptions.map((opt) => {
      const id = opt.value.slice("cap:".length);
      return { ...opt, label: capNames?.get(id) || id };
    });
  }, [capOptions, capNames]);

  const typeOptions = useMemo(() => {
    return counts.filter(([t]) => t.startsWith("type:"))
      .map(([tag, count]) => {
        const agentType = tag.slice("type:".length);
        const def = cachedDefinition(agentType);
        return { value: tag, label: def?.displayName || agentType, count };
      });
  }, [counts]);

  const otherTags = useMemo(() => {
    return counts.filter(([t]) => {
      if (t.startsWith("cap:")) return false;
      if (t.startsWith("type:")) return false;
      if (t.startsWith("owner:")) return false;
      return true;
    }).map(([tag, count]) => ({ value: tag, label: chipLabel(tag), count }));
  }, [counts]);

  // Owner options with counts
  const ownerOptions = useMemo(() => {
    const opts = [];
    if (ownerFilteringEnabled) {
      const mySubject = effectiveOwner(user?.subject);
      opts.push({ value: "all", label: "All owners", count: instances.length });
      opts.push({ value: "mine", label: "Mine", count: instances.filter((i) => effectiveOwner(i.spec.owner) === mySubject).length });
      opts.push({ value: "unowned", label: "Unowned", count: instances.filter((i) => effectiveOwner(i.spec.owner) === "none:").length });
      uniqueOwners.forEach((o) => {
        opts.push({ value: o, label: o, count: instances.filter((i) => effectiveOwner(i.spec.owner) === o).length });
      });
    }
    return opts;
  }, [ownerFilteringEnabled, instances, uniqueOwners, user]);

  const capSelected = selected.filter((t) => t.startsWith("cap:"));
  const typeSelected = selected.filter((t) => t.startsWith("type:"));
  const otherSelected = selected.filter((t) => !t.startsWith("cap:") && !t.startsWith("type:"));

  const removeTag = (tag) => onChange(selected.filter((t) => t !== tag));
  const clearAll = () => onChange([]);

  const hasActiveFilters = selected.length > 0 || query || ownerFilter !== "all";

  return (
    <section className="mb-3 space-y-2" aria-label="Filter agents">
      <div className="rounded-lg border border-border bg-card p-3 space-y-3">
        <div className="text-xs font-medium text-muted-foreground">Filter agents</div>
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-2">
          {/* Search */}
          <div>
            <label className="text-[11px] text-muted-foreground block mb-1">Search</label>
            <input
              aria-label="Search agents"
              value={query}
              onChange={(event) => onQueryChange(event.target.value)}
              placeholder="Agent name…"
              className="w-full rounded-md border border-border bg-background px-2 py-1.5 text-xs focus:outline-none focus:ring-1 focus:ring-accent/40"
            />
          </div>

          {/* Capabilities */}
          <div>
            <label className="text-[11px] text-muted-foreground block mb-1">Capabilities</label>
            <MultiSelectList
              name="capabilities"
              options={enrichedCapOptions}
              selected={capSelected}
              onChange={(next) => onChange([...next, ...typeSelected, ...otherSelected])}
              disabled={enrichedCapOptions.length === 0}
            />
          </div>

          {/* Agent type */}
          <div>
            <label className="text-[11px] text-muted-foreground block mb-1">Agent type</label>
            <MultiSelectList
              name="agent types"
              options={typeOptions}
              selected={typeSelected}
              onChange={(next) => onChange([...capSelected, ...next, ...otherSelected])}
              disabled={typeOptions.length === 0}
            />
          </div>

          {/* Owner */}
          {ownerFilteringEnabled && (
            <div>
              <label className="text-[11px] text-muted-foreground block mb-1">Owner</label>
              <select
                value={ownerFilter}
                onChange={(e) => onOwnerFilterChange(e.target.value)}
                className="w-full text-xs rounded-md border border-border bg-background px-2 py-1.5 text-muted-foreground focus:outline-none focus:ring-1 focus:ring-accent/40"
                aria-label="Filter by owner"
              >
                <option value="all">All owners</option>
                <option value="mine">Mine</option>
                <option value="unowned">Unowned</option>
                {uniqueOwners.map((o) => (
                  <option key={o} value={o}>{o}</option>
                ))}
              </select>
            </div>
          )}

          {/* Other tags */}
          <div>
            <label className="text-[11px] text-muted-foreground block mb-1">Other tags</label>
            <MultiSelectList
              name="tags"
              options={otherTags}
              selected={otherSelected}
              onChange={(next) => onChange([...capSelected, ...typeSelected, ...next])}
              disabled={otherTags.length === 0}
            />
          </div>
        </div>

        {/* Active filters */}
        {hasActiveFilters && (
          <div className="flex flex-wrap items-center gap-1.5 pt-1 border-t border-border">
            <span className="text-[11px] text-muted-foreground">Active filters:</span>
            {query && (
              <button
                type="button"
                onClick={() => onQueryChange("")}
                className="inline-flex items-center gap-1 rounded-full bg-primary/20 px-2 py-0.5 text-xs"
              >
                Search: {query} <X className="h-3 w-3" />
              </button>
            )}
            {selected.map((tag) => (
              <button
                key={tag}
                type="button"
                onClick={() => removeTag(tag)}
                className="rounded-full bg-primary/20 px-2 py-0.5 text-xs"
              >
                {chipLabel(tag)} <X className="h-3 w-3 inline" />
              </button>
            ))}
            {ownerFilteringEnabled && ownerFilter !== "all" && (
              <button
                type="button"
                onClick={() => onOwnerFilterChange("all")}
                className="rounded-full bg-primary/20 px-2 py-0.5 text-xs"
              >
                Owner: {ownerFilter} <X className="h-3 w-3 inline" />
              </button>
            )}
            <button
              type="button"
              onClick={() => { clearAll(); onQueryChange(""); if (ownerFilteringEnabled) onOwnerFilterChange("all"); }}
              className="text-xs text-muted-foreground hover:text-foreground ml-1"
            >
              Clear filters
            </button>
          </div>
        )}
      </div>
    </section>
  );
}
