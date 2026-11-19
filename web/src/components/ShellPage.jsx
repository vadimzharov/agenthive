import React, { useState } from "react";
import { TriangleAlert } from "lucide-react";
import { ExecTerminal } from "./ExecTerminal";
import { COPY_HINT } from "../lib/terminalClipboard";

// A real shell inside the instance's own container -- AgentHive's
// backend acting as its own `kubectl exec` client (see internal/apiserver/
// shell.go), bridged here over a WebSocket. Deliberately separate from
// AgentTerminalPage.jsx's embedded ttyd iframe: that page shows whichever
// agent happens to be running (and only exists for agent types/toggles
// that have one); this one is a plain shell, available for every instance
// regardless of agentType or mode, for checking files/running commands --
// not something routed through the agent at all.
//
// The `as` prop controls which shell mode: "root" (default, runs as root
// with a warning banner) or "agent" (drops to the agent's uid/gid via
// su-exec, shows identity banner). Pure content -- no header/back-button/
// loading chrome of its own. Those live in AgentPage.jsx.
export function ShellPage({ instance, as = "root" }) {
  const [status, setStatus] = useState("connecting"); // connecting | open | closed

  const isRunning = instance.phase === "Running";
  const isAgent = as === "agent";
  const wsPath = `/api/instances/${encodeURIComponent(instance.spec.name)}/shell?as=${as}`;

  return (
    <div className="flex h-full flex-col">
      {isRunning && !isAgent && (
        <div className="flex items-center gap-2 bg-amber-500/10 px-6 py-1.5 text-xs text-amber-400 shrink-0">
          <TriangleAlert className="h-3.5 w-3.5 shrink-0" />
          This shell runs as <strong className="font-semibold">root</strong> -- the agent itself always runs as a
          non-root user. Anything you do here has a wider blast radius than the agent's own permissions.
        </div>
      )}

      {isRunning && (
        <div className="shrink-0 border-b border-border px-6 py-1 text-xs text-muted-foreground">{COPY_HINT}</div>
      )}
      <div className="flex-1 overflow-hidden bg-black">
        {!isRunning ? (
          <div className="max-w-xl mx-auto px-8 py-8">
            <p className="text-sm text-muted-foreground">
              {instance.phase === "Succeeded" || instance.phase === "Failed"
                ? "This task has finished -- its container is no longer running, so there's nothing to open a shell into."
                : `Not ready yet (phase: ${instance.phase}${instance.message ? ` -- ${instance.message}` : ""}). The shell will connect once the pod is running.`}
            </p>
          </div>
        ) : (
          <ExecTerminal
            key={`${instance.spec.name}-${as}`}
            wsPath={wsPath}
            onStatus={setStatus}
          />
        )}
      </div>
      {isRunning && (
        <div className="shrink-0 border-t border-border px-6 py-1 text-right text-xs text-muted-foreground">
          {status === "open" ? "Connected" : status === "connecting" ? "Connecting…" : "Disconnected"}
        </div>
      )}
    </div>
  );
}
