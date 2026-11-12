import React from "react";
import { cn } from "../../lib/utils";

export function Field({ label, hint, children, className }) {
  return (
    <label className={cn("block my-3 text-sm", className)}>
      <span className="font-medium text-foreground">{label}</span>
      {hint ? <span className="ml-1.5 text-xs text-muted-foreground">{hint}</span> : null}
      <div className="mt-1">{children}</div>
    </label>
  );
}

export function Hint({ children }) {
  return <p className="text-xs leading-relaxed text-muted-foreground mb-3">{children}</p>;
}
