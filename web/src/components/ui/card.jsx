import React from "react";
import { cn } from "../../lib/utils";

export function Card({ className, ...props }) {
  return <div className={cn("rounded-lg border border-border bg-card shadow-sm", className)} {...props} />;
}

export function Fieldset({ legend, hint, children, className }) {
  return (
    <fieldset className={cn("rounded-lg border border-border p-4 my-4", className)}>
      <legend className="-ml-1 mb-1 px-1 text-sm font-semibold text-foreground">{legend}</legend>
      {hint ? <Hint>{hint}</Hint> : null}
      {children}
    </fieldset>
  );
}

function Hint({ children }) {
  return <p className="text-xs leading-relaxed text-muted-foreground mb-3">{children}</p>;
}
