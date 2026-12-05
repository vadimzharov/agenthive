import React from "react";

export function TagChips({ instance, onTagClick, max, parentName }) {
  const tags = [
    ...(instance.spec.tags || []).map((tag) => ({ tag, system: false })),
    ...(instance.systemTags || []).map((tag) => ({ tag, system: true })),
  ];
  const visible = max ? tags.slice(0, max) : tags;
  const hidden = tags.slice(visible.length);
  const label = (tag) => tag.startsWith("parent:") && parentName
    ? `parent:${parentName}`
    : tag;
  return (
    <div className="flex flex-wrap gap-1">
      {visible.map(({ tag, system }) => (
        <button
          type="button"
          key={`${system}-${tag}`}
          title={label(tag)}
          onClick={(event) => {
            event.stopPropagation();
            onTagClick?.(tag);
          }}
          className={`rounded-full border px-1.5 py-0.5 text-[10px] hover:ring-1 hover:ring-accent ${system ? "border-border text-muted-foreground" : "border-accent/40 text-accent"}`}
        >
          {label(tag)}
        </button>
      ))}
      {hidden.length > 0 && (
        <span
          className="rounded-full border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground"
          title={hidden.map(({ tag }) => label(tag)).join(", ")}
        >
          +{hidden.length}
        </span>
      )}
    </div>
  );
}
