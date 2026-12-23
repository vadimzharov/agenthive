import React from "react";
import { cn } from "../../lib/utils";

// An on/off switch (#1195). A <button role="switch"> so Space and Enter
// toggle it and screen readers announce its state. stateLabels, e.g.
// ["Off", "Allowed"], shows the state as text next to it.
export const Switch = React.forwardRef(({ checked, onCheckedChange, disabled, className, stateLabels, ...props }, ref) => (
  <span className="inline-flex items-center gap-2">
    <button
      ref={ref}
      type="button"
      role="switch"
      aria-checked={!!checked}
      disabled={disabled}
      onClick={() => onCheckedChange?.(!checked)}
      className={cn(
        "relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border border-transparent transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/40 disabled:cursor-not-allowed disabled:opacity-50",
        checked ? "bg-accent" : "bg-muted-foreground/30",
        className
      )}
      {...props}
    >
      <span className={cn("pointer-events-none block h-4 w-4 rounded-full bg-background shadow transition-transform", checked ? "translate-x-4" : "translate-x-0.5")} />
    </button>
    {stateLabels && <span className="text-sm text-muted-foreground" aria-hidden="true">{checked ? stateLabels[1] : stateLabels[0]}</span>}
  </span>
));
Switch.displayName = "Switch";
