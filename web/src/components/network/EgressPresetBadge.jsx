import React from "react";
import { cn } from "../../lib/utils";

// Shared attach-mode badge used by both the Network page table and the
// Network step in the dialog.  Styles match the Network page:
// REQUIRED — amber, DEFAULT — blue, OPTIONAL — grey.
const ATTACH_STYLES = {
  required: "border-amber-500/40 bg-amber-500/10 text-amber-500",
  default: "border-blue-500/40 bg-blue-500/10 text-blue-400",
  optional: "border-border bg-muted/30 text-muted-foreground",
};

export function EgressPresetBadge({ attach, className }) {
  const style = ATTACH_STYLES[attach] || ATTACH_STYLES.optional;
  return (
    <span
      className={cn(
        "inline-flex items-center rounded border px-1.5 py-px text-[10px] font-semibold uppercase tracking-[0.05em]",
        style,
        className,
      )}
    >
      {attach || "optional"}
    </span>
  );
}
