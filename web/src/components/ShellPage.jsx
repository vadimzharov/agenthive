import React, { useState } from "react";
import { ExecTerminal } from "./ExecTerminal";
import { COPY_HINT } from "../lib/terminalClipboard";
import { agentReadyState } from "../lib/agentReady.js";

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

  const readiness = agentReadyState(instance);
  const isRunning = readiness.ready;
  const wsPath = `/api/instances/${encodeURIComponent(instance.spec.id)}/shell`;

  return (
    <div className="flex h-full flex-col">

      {isRunning && (
        <div className="shell-controls-row flex shrink-0 items-center justify-between border-b border-border px-4 py-1.5 text-xs text-muted-foreground">
          <span className="text-muted-foreground">Bash</span>
          <div className="flex items-center gap-3">
            <span>{status === "open" ? "Connected" : status === "connecting" ? "Connecting…" : "Disconnected"}</span>
            <button type="button" aria-label="Terminal help" title={COPY_HINT} className="inline-flex h-5 w-5 items-center justify-center rounded-full border border-border font-semibold hover:text-foreground">?</button>
          </div>
        </div>
      )}
      <div className="flex-1 overflow-hidden bg-black">
        {!isRunning ? (
          <div className="max-w-xl mx-auto px-8 py-8">
            <p className="text-sm text-muted-foreground">
              {readiness.message}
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
    </div>
  );
}
