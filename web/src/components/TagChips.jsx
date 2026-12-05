import React from "react";
import { visibleTagChips } from "./tagChips.js";

export function TagChips({ instance, onTagClick, max, className = "" }) {
  const { visible, hidden } = visibleTagChips(instance.spec.tags, max);
  return (
    <div className={`flex flex-wrap gap-1 ${className}`}>
      {visible.map((tag) => (
        <button
          type="button"
          key={tag}
          title={tag}
          onClick={(event) => {
            event.stopPropagation();
            onTagClick?.(tag);
          }}
          className="rounded-full border border-accent/40 px-1.5 py-0.5 text-[10px] text-accent hover:ring-1 hover:ring-accent"
        >
          {tag}
        </button>
      ))}
      {hidden.length > 0 && (
        <span
          className="rounded-full border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground"
          title={hidden.join(", ")}
        >
          +{hidden.length}
        </span>
      )}
    </div>
  );
}
