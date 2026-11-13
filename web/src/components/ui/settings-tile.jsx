import React from "react";
import { Card } from "./card";
import { cn } from "../../lib/utils";

// One self-contained settings section on the Settings page -- title +
// description + whatever content, optionally a footer bar for actions
// (e.g. a Save button). As more settings land, each gets its own tile
// rather than growing a single page-wide block. headerRight is an optional
// extra control (e.g. a view-switch pill) shown beside the title/
// description instead of below them.
export function SettingsTile({ title, description, children, footer, headerRight, className }) {
  return (
    <Card className={cn("overflow-hidden", className)}>
      <div className="px-5 py-4 border-b border-border flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 className="text-sm font-semibold text-foreground">{title}</h3>
          {description ? <p className="text-xs text-muted-foreground mt-1 leading-relaxed">{description}</p> : null}
        </div>
        {headerRight ? <div className="shrink-0">{headerRight}</div> : null}
      </div>
      <div className="p-5">{children}</div>
      {footer ? <div className="flex items-center gap-3 px-5 py-4 border-t border-border bg-muted/40">{footer}</div> : null}
    </Card>
  );
}
