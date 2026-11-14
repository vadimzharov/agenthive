import React from "react";
import { cn } from "../../lib/utils";

// A row of tiles for a fixed, small option set -- the non-dropdown
// alternative to Select for fields where the choices are hardcoded (not
// catalog/API-driven) and few enough to scan at a glance. Each option is
// { value, label, icon?: Component, description? }.
export function TileSelect({ options, value, onValueChange, disabled, className }) {
  return (
    <div className={cn("grid gap-2", className)} style={{ gridTemplateColumns: `repeat(${options.length}, minmax(0, 1fr))` }}>
      {options.map((opt) => {
        const selected = opt.value === value;
        const Icon = opt.icon;
        return (
          <button
            key={opt.value}
            type="button"
            disabled={disabled}
            onClick={() => onValueChange(opt.value)}
            aria-pressed={selected}
            className={cn(
              "flex flex-col items-center justify-center gap-1.5 rounded-md border px-3 py-2.5 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50 disabled:pointer-events-none disabled:opacity-50",
              selected
                ? "border-accent bg-accent/10 text-foreground"
                : "border-border bg-transparent text-muted-foreground hover:bg-muted hover:text-foreground"
            )}
          >
            {Icon ? <Icon className={cn("h-4 w-4", selected ? "text-accent" : "")} /> : null}
            <span>{opt.label}</span>
            {opt.description ? (
              <span className="text-[10px] font-normal leading-tight text-muted-foreground text-center">
                {opt.description}
              </span>
            ) : null}
          </button>
        );
      })}
    </div>
  );
}
