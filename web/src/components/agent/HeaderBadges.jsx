import React, { useState } from "react";
import * as Popover from "@radix-ui/react-popover";
import { HeaderPill } from "../ui/badge";
import { cn } from "../../lib/utils";

// A tooltip that opens on hover and on keyboard focus. It renders in a portal,
// because the agent header clips whatever overflows its columns.
export function Tip({ text, className, children }) {
  const [open, setOpen] = useState(false);
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Anchor asChild>
        <span
          tabIndex={0}
          role="note"
          aria-label={text}
          className={cn("inline-flex shrink-0 rounded-full outline-none focus-visible:ring-2 focus-visible:ring-primary", className)}
          onMouseEnter={() => setOpen(true)}
          onMouseLeave={() => setOpen(false)}
          onFocus={() => setOpen(true)}
          onBlur={() => setOpen(false)}
        >
          {children}
        </span>
      </Popover.Anchor>
      <Popover.Portal>
        <Popover.Content
          role="tooltip"
          sideOffset={6}
          collisionPadding={8}
          onOpenAutoFocus={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => event.preventDefault()}
          // Only the badge opens and closes this. Focusing the badge counts as
          // "outside" the popover, and would close it again.
          onInteractOutside={(event) => event.preventDefault()}
          className="pointer-events-none z-[70] max-w-xs rounded-md border border-border bg-card px-3 py-2 text-xs text-foreground shadow-lg"
        >
          {text}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

const TONES = {
  amber: "border-amber-500/40 bg-amber-500/10 text-amber-300",
  red: "border-red-500/40 bg-red-500/10 text-red-300",
};

export function WarningBadge({ tone = "amber", icon: Icon, text, children }) {
  return <Tip text={text}><HeaderPill className={TONES[tone]}><Icon className="h-3 w-3" /> {children}</HeaderPill></Tip>;
}

export function ChildrenBadge({ agents, active, limit, stateOf, onOpenAgent, onOpenStatus }) {
  const [open, setOpen] = useState(false);
  const atLimit = active >= limit;
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger className={cn("inline-flex h-5 shrink-0 items-center rounded-full border px-2 text-xs font-medium leading-none outline-none focus-visible:ring-2 focus-visible:ring-primary", atLimit ? TONES.amber : "border-border bg-muted text-muted-foreground")}>
        Children {active}/{limit}
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content align="start" sideOffset={6} collisionPadding={8} aria-label="Child agents" className="z-50 max-h-80 w-64 overflow-y-auto rounded-md border border-border bg-card p-3 text-xs text-foreground shadow-lg">
          <p className="mb-2 font-medium">Child agents</p>
          {agents.length > 0
            ? <ul className="space-y-1">{agents.map((child) => <li key={child.spec.id} className="flex items-center justify-between gap-3"><button type="button" className="truncate text-accent hover:underline" onClick={() => { setOpen(false); onOpenAgent?.(child); }}>{child.spec.name}</button><span className="shrink-0 text-muted-foreground">{stateOf(child)}</span></li>)}</ul>
            : <p className="text-muted-foreground">No child agents.</p>}
          {atLimit && <p className="mt-2 text-amber-300">Limit reached; the server will reject another child.</p>}
          {onOpenStatus && <button type="button" className="mt-2 text-accent underline" onClick={() => { setOpen(false); onOpenStatus(); }}>AgentHive access on Status</button>}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
