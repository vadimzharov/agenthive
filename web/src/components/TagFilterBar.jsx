import React, { useMemo, useState } from "react";

export function TagFilterBar({ instances, selected, onChange, query, onQueryChange }) {
  const [search, setSearch] = useState("");
  const counts = useMemo(() => {
    const result = new Map();
    for (const instance of instances) {
      const tags = new Set([...(instance.spec.tags || []), ...(instance.systemTags || [])]);
      for (const tag of tags) result.set(tag, (result.get(tag) || 0) + 1);
    }
    return [...result].sort(([a], [b]) => a.localeCompare(b));
  }, [instances]);
  const visible = counts.filter(([tag]) => tag.toLowerCase().includes(search.toLowerCase()));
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
              {tag} <span className="opacity-60">{count}</span>
            </button>
          ))}
        </div>
      )}
    </section>
  );
}
