import React from "react";
import * as CollapsiblePrimitive from "@radix-ui/react-collapsible";
import { ChevronDown } from "lucide-react";
import { cn } from "../../lib/utils";

// A Fieldset (see card.jsx) that starts collapsed -- for optional,
// create-time-advanced settings that most admins should never need to
// open. Always starts closed (no smart "open if already configured" logic
// -- Radix's defaultOpen is read once at mount, which would be stale by
// the time an edit dialog's form state loads, so a fixed default keeps
// this predictable instead of flaky).
export function CollapsibleFieldset({ legend, hint, children, className }) {
  return (
    <CollapsiblePrimitive.Root className={cn("rounded-lg border border-border my-4", className)}>
      <CollapsiblePrimitive.Trigger className="group flex w-full items-center justify-between gap-2 px-4 py-3 text-left">
        <span className="text-sm font-semibold text-foreground">{legend}</span>
        <ChevronDown className="h-4 w-4 shrink-0 text-muted-foreground transition-transform duration-200 group-data-[state=open]:rotate-180" />
      </CollapsiblePrimitive.Trigger>
      <CollapsiblePrimitive.Content className="px-4 pb-4 overflow-hidden data-[state=closed]:animate-none">
        {hint ? <p className="text-xs leading-relaxed text-muted-foreground mb-3">{hint}</p> : null}
        {children}
      </CollapsiblePrimitive.Content>
    </CollapsiblePrimitive.Root>
  );
}
