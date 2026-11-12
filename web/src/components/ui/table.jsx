import React from "react";
import { cn } from "../../lib/utils";

export function Table({ className, ...props }) {
  return (
    <div className="w-full overflow-x-auto">
      <table className={cn("w-full text-sm border-collapse", className)} {...props} />
    </div>
  );
}
export function Thead({ className, ...props }) {
  return <thead className={cn("bg-muted/50", className)} {...props} />;
}
export function Th({ className, ...props }) {
  return (
    <th
      className={cn(
        "text-left py-2.5 px-3 text-xs font-semibold uppercase tracking-wide text-muted-foreground border-b border-border",
        className
      )}
      {...props}
    />
  );
}
export function Tbody(props) {
  return <tbody {...props} />;
}
export function Tr({ className, ...props }) {
  return <tr className={cn("border-b border-border last:border-0 hover:bg-muted/40", className)} {...props} />;
}
export function Td({ className, ...props }) {
  return <td className={cn("py-2.5 px-3 align-middle", className)} {...props} />;
}
