import React from "react";
import { diffLines } from "./diff.js";

const LINE_STYLE = {
  added: "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  removed: "bg-red-500/10 text-red-700 dark:text-red-300",
  equal: "text-muted-foreground",
};

const LINE_MARK = { added: "+", removed: "−", equal: " " };

export function DiffView({ oldText = "", newText = "" }) {
  const lines = diffLines(oldText.split("\n"), newText.split("\n"));

  return (
    <div aria-label="Unified diff" className="overflow-x-auto rounded-md border border-border bg-background font-mono text-xs">
      <div className="min-w-max py-1">
        {lines.map((line, index) => (
          <div key={`${line.type}-${index}`} className={`flex min-h-5 whitespace-pre ${LINE_STYLE[line.type]}`}>
            <span aria-hidden="true" className="w-7 shrink-0 select-none text-center opacity-70">{LINE_MARK[line.type]}</span>
            <span>{line.value || " "}</span>
          </div>
        ))}
        {lines.length === 0 && <p className="px-3 py-2 text-muted-foreground">No differences.</p>}
      </div>
    </div>
  );
}
