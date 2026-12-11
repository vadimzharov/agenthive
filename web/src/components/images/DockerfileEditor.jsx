import React from "react";
import { Textarea } from "../ui/input";
import { changedLines } from "./recipeLogic.js";

export function DockerfileEditor({ saved, value, onChange }) {
  const lines = value.split("\n");
  const changed = changedLines(saved, value);
  return (
    <div className="overflow-auto rounded-md border border-border bg-black/20 font-mono text-xs">
      <div className="flex min-w-full items-start">
        <div className="select-none bg-muted/30 px-3 py-3 text-right text-muted-foreground">
          {lines.map((_, index) => (
            <div
              key={index}
              className={`h-[1.5em] ${changed.has(index + 1) ? "text-emerald-400" : ""}`}
            >
              {index + 1}
            </div>
          ))}
        </div>
        <Textarea
          aria-label="Dockerfile"
          wrap="off"
          className="min-h-0 min-w-0 flex-1 resize-none border-0 rounded-none px-0 py-3 leading-[1.5]"
          style={{ height: `${Math.max(lines.length, 1) * 1.5 + 2}em` }}
          value={value}
          onChange={(event) => onChange(event.target.value)}
        />
      </div>
    </div>
  );
}
