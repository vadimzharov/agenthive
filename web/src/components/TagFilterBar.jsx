import React, { useState } from "react";
import { tagCounts } from "../lib/tagFilter.js";

export function TagFilterBar({ instances, allInstances = instances, selected, onChange, query, onQueryChange }) {
  const [search, setSearch] = useState("");
  const counts = tagCounts(instances);
  const namesById = new Map(allInstances.map((instance) => [instance.spec.id, instance.spec.name]));
  const label = (tag) => tag.startsWith("parent:")
    ? `parent:${namesById.get(tag.slice("parent:".length)) || tag.slice("parent:".length)}`
    : tag;
  const visible = counts.filter(([tag]) => label(tag).toLowerCase().includes(search.toLowerCase()));
  const toggle = (tag) => onChange(
    selected.includes(tag)
      ? selected.filter((item) => item !== tag)
      : [...selected, tag]
  );

  return (
    <section className="mb-3 space-y-2" aria-label="Tag filters">
      <div className="flex flex-wrap items-center gap-2">
        <input
          aria-label="Search agents"
          value={query}
          onChange={(event) => onQueryChange(event.target.value)}
          placeholder="Search agents…"
          className="rounded-md border border-border bg-background px-2 py-1 text-xs"
        />
        {selected.map((tag) => (
          <button
            key={tag}
            type="button"
            onClick={() => toggle(tag)}
            className="rounded-full bg-primary/20 px-2 py-1 text-xs"
          >
            {tag} ×
          </button>
        ))}
        {selected.length > 0 && (
          <button
            type="button"
            onClick={() => onChange([])}
            className="text-xs text-muted-foreground"
          >
            Clear tags
          </button>
        )}
        <input
          aria-label="Find tags"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          placeholder="Find tags…"
          className="ml-auto rounded-md border border-border bg-background px-2 py-1 text-xs"
        />
      </div>
      {visible.length > 0 && (
        <div className="flex flex-wrap gap-1">
          {visible.map(([tag, count]) => (
            <button
              type="button"
              key={tag}
              onClick={() => toggle(tag)}
              aria-pressed={selected.includes(tag)}
              className={`rounded-full border px-2 py-1 text-xs ${selected.includes(tag) ? "border-primary bg-primary/15" : "border-border text-muted-foreground"}`}
            >
              {label(tag)} <span className="opacity-60">{count}</span>
            </button>
          ))}
        </div>
      )}
    </section>
  );
}
