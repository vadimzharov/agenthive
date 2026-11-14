import React from "react";
import { ArrowLeft, ExternalLink } from "lucide-react";
import { Button } from "./ui/button";
import { PhaseBadge } from "./ui/badge";
import { cn } from "../lib/utils";
import { AgentTerminalPage } from "./AgentTerminalPage";
import { ShellPage } from "./ShellPage";

const TABS = [
  { id: "terminal", label: "TTY" },
  { id: "shell", label: "Shell" },
];

// Single full-bleed page for an instance, with TTY and Shell as tabs of
// the same page (see issue #13) rather than two separate sidebar
// destinations -- the sidebar just navigates here, and `tab` (sub-state
// of the "agent" view) decides which of AgentTerminalPage/ShellPage's
// content renders below the shared header.
export function AgentPage({ instance, loading, tab, onTabChange, onBack }) {
  if (loading) {
    return (
      <div className="max-w-5xl mx-auto px-8 py-8">
        <p className="text-sm text-muted-foreground">Loading…</p>
      </div>
    );
  }

  if (!instance) {
    return (
      <div className="max-w-5xl mx-auto px-8 py-8">
        <p className="text-sm text-destructive mb-4">This instance no longer exists.</p>
        <Button variant="secondary" onClick={onBack}>
          <ArrowLeft className="h-4 w-4" /> Back to Agents
        </Button>
      </div>
    );
  }

  const name = instance.spec.name;
  const activeTab = tab === "shell" ? "shell" : "terminal";

  return (
    <div className="flex h-screen flex-col">
      <div className="flex items-center justify-between gap-4 border-b border-border px-6 py-3 shrink-0">
        <div className="flex items-center gap-3">
          <Button variant="ghost" size="sm" onClick={onBack}>
            <ArrowLeft className="h-3.5 w-3.5" /> Agents
          </Button>
          <span className="font-medium text-sm">{name}</span>
          <PhaseBadge phase={instance.phase} title={instance.message || ""} />
        </div>

        <div className="flex items-center rounded-md bg-muted p-0.5">
          {TABS.map(({ id, label }) => (
            <button
              key={id}
              type="button"
              onClick={() => onTabChange(id)}
              className={cn(
                "rounded-[5px] px-3 py-1 text-xs font-medium transition-colors",
                activeTab === id ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"
              )}
            >
              {label}
            </button>
          ))}
        </div>

        {activeTab === "terminal" && instance.url ? (
          <a
            href={instance.url}
            target="_blank"
            rel="noreferrer"
            className="flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground"
          >
            Open in new tab <ExternalLink className="h-3 w-3" />
          </a>
        ) : (
          <div />
        )}
      </div>

      <div className="flex-1 overflow-hidden">
        {activeTab === "terminal" ? <AgentTerminalPage instance={instance} /> : <ShellPage instance={instance} />}
      </div>
    </div>
  );
}
