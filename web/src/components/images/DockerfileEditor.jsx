import React, { useEffect, useRef } from "react";
import { Textarea } from "../ui/input";
import { changedLines } from "./recipeLogic.js";

export function DockerfileEditor({ saved, value, onChange, failingLine }) {
  const container = useRef(null);
  const lines = value.split("\n");
  const changed = changedLines(saved, value);
  const rowClass = "h-[18px] text-xs leading-[18px]";
  useEffect(() => {
    if (failingLine && container.current) container.current.scrollTop = Math.max(0, (failingLine - 1) * 18);
  }, [failingLine, value]);
  return (
    <div ref={container} className="max-h-[70vh] overflow-auto rounded-md border border-border bg-black/20 font-mono text-xs">
      <div className="flex min-w-full items-start">
        <div className="select-none self-stretch bg-muted/30 px-3 py-3 text-right text-muted-foreground text-xs leading-[18px]">
          {lines.map((_, index) => (
            <div
              key={index}
              className={`${rowClass} ${failingLine === index + 1 ? "border-l-2 border-red-400 bg-red-900/50 text-red-300" : changed.has(index + 1) ? "border-l-2 border-emerald-400 bg-emerald-900/40 text-emerald-300" : "border-l-2 border-transparent"}`}
            >
              {index + 1}
            </div>
          ))}
        </div>
        <Textarea
          aria-label="Dockerfile"
          wrap="off"
          className="min-h-0 min-w-0 flex-1 resize-none border-0 rounded-none px-0 py-3 text-xs leading-[18px]"
          style={{ height: `${Math.max(lines.length, 1) * 18 + 24}px` }}
          value={value}
          onChange={(event) => onChange(event.target.value)}
        />
      </div>
    </div>
  );
}
