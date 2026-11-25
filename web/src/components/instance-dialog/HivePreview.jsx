import React from "react";
import { cn } from "../../../lib/utils";

export function HivePreview({ podSecurity }) {
  return (
    <div className="flex items-center justify-center gap-2 rounded-md border border-border bg-muted/30 px-4 py-3">
      <div className={cn("h-5 w-5 rounded-full border-2", podSecurity.level === "restricted" ? "border-emerald-500" : "border-amber-500")} />
      <span className="text-xs text-muted-foreground">Pod security: {podSecurity.level}</span>
    </div>
  );
}
