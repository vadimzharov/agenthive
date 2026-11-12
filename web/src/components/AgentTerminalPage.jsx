import React from "react";
import { ArrowLeft, ExternalLink } from "lucide-react";
import { Button } from "./ui/button";
import { PhaseBadge } from "./ui/badge";

// Embeds an instance's own ttyd terminal directly in the dashboard,
// reverse-proxied by AgentHive's backend (see internal/apiserver/
// terminal.go) so the admin never needs the instance's own public
// URL/Ingress, or to separately log into ttyd's basic auth. Claude always
// has one (ttyd is its only UI); opencode only has one when its
// "Terminal (ttyd)" toggle is on (see values.yaml's opencodeTerminal) --
// opencode's own web UI is a different kind of thing entirely (a full
// app, not a terminal), never embedded here regardless.
export function AgentTerminalPage({ instance, loading, onBack }) {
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
  // Claude and Codex both wrap themselves in ttyd+tmux as their only UI
  // (no native web UI either way) -- opencode only has one when its own
  // separate "Terminal (ttyd)" toggle is on.
  const alwaysHasTerminal = instance.spec.agentType === "claude" || instance.spec.agentType === "codex";
  const hasTerminal = alwaysHasTerminal || instance.spec.opencodeTerminalEnabled === true;
  const isRunning = instance.phase === "Running";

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
        {instance.url && (
          <a
            href={instance.url}
            target="_blank"
            rel="noreferrer"
            className="flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground"
          >
            Open in new tab <ExternalLink className="h-3 w-3" />
          </a>
        )}
      </div>

      <div className="flex-1 overflow-hidden">
        {!hasTerminal ? (
          <div className="max-w-xl mx-auto px-8 py-8">
            <p className="text-sm text-muted-foreground">
              This <code>{instance.spec.agentType || "opencode"}</code> instance has no terminal enabled -- turn on
              "Terminal (ttyd)" when editing it to embed one here.
              {instance.url ? (
                <>
                  {" "}
                  Its own UI is still available directly:{" "}
                  <a href={instance.url} target="_blank" rel="noreferrer" className="text-accent underline">
                    {instance.url}
                  </a>
                  .
                </>
              ) : (
                " No public URL is configured for it either (set one under Ingress host when editing the instance)."
              )}
            </p>
          </div>
        ) : !isRunning ? (
          <div className="max-w-xl mx-auto px-8 py-8">
            <p className="text-sm text-muted-foreground">
              Not ready yet (phase: {instance.phase}
              {instance.message ? ` -- ${instance.message}` : ""}). The terminal will load once the pod is running.
            </p>
          </div>
        ) : (
          <iframe
            key={name}
            src={`/api/instances/${encodeURIComponent(name)}/terminal/`}
            title={`${name} terminal`}
            className="w-full h-full border-0"
          />
        )}
      </div>
    </div>
  );
}
