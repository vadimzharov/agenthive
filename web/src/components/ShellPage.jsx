import React, { useState } from "react";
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
// Runs as the agent user (UID 1000) — the container no longer starts as
// root, so there is no root/agent distinction. Pure content -- no
// header/back-button/loading chrome of its own. Those live in AgentPage.jsx.
export function ShellPage({ instance, onUploadFiles, pendingInsert = "", onInsertSent }) {
  const [status, setStatus] = useState("connecting"); // connecting | open | closed

  const isRunning = instance.phase === "Running";
  const wsPath = `/api/instances/${encodeURIComponent(instance.spec.id)}/shell`;

  return (
    <div className="flex h-full flex-col">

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
            key={instance.spec.id}
            wsPath={wsPath}
            onStatus={setStatus}
            onUploadFiles={onUploadFiles}
            pendingInsert={pendingInsert}
            onInsertSent={onInsertSent}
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
