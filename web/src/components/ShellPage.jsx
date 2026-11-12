import React, { useEffect, useRef, useState } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { ArrowLeft, TriangleAlert } from "lucide-react";
import { Button } from "./ui/button";
import { PhaseBadge } from "./ui/badge";

// A real shell inside the instance's own container -- AgentHive's
// backend acting as its own `kubectl exec` client (see internal/apiserver/
// shell.go), bridged here over a WebSocket. Deliberately separate from
// AgentTerminalPage.jsx's embedded ttyd iframe: that page shows whichever
// agent happens to be running (and only exists for agent types/toggles
// that have one); this one is a plain shell, available for every instance
// regardless of agentType or mode, for checking files/running commands --
// not something routed through the agent at all.
export function ShellPage({ instance, loading, onBack }) {
  const containerRef = useRef(null);
  const [status, setStatus] = useState("connecting"); // connecting | open | closed

  useEffect(() => {
    if (!instance || instance.phase !== "Running") return;
    const name = instance.spec.name;

    const term = new Terminal({ cursorBlink: true, convertEol: true });
    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);
    term.open(containerRef.current);
    fitAddon.fit();

    const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${proto}//${window.location.host}/api/instances/${encodeURIComponent(name)}/shell`);

    function sendResize() {
      ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
    }

    ws.onopen = () => {
      setStatus("open");
      sendResize();
    };
    ws.onclose = () => setStatus("closed");
    ws.onerror = () => setStatus("closed");
    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        if (msg.type === "stdout") term.write(msg.data);
      } catch {
        // Not a message we understand -- ignore rather than crash the
        // session over one bad frame.
      }
    };

    const dataSub = term.onData((data) => {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: "stdin", data }));
      }
    });
    const resizeSub = term.onResize(() => {
      if (ws.readyState === WebSocket.OPEN) sendResize();
    });

    const resizeObserver = new ResizeObserver(() => fitAddon.fit());
    resizeObserver.observe(containerRef.current);

    return () => {
      resizeObserver.disconnect();
      dataSub.dispose();
      resizeSub.dispose();
      ws.close();
      term.dispose();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [instance?.spec?.name, instance?.phase]);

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
        {isRunning && (
          <span className="text-xs text-muted-foreground">
            {status === "open" ? "Connected" : status === "connecting" ? "Connecting…" : "Disconnected"}
          </span>
        )}
      </div>

      {isRunning && (
        <div className="flex items-center gap-2 bg-amber-500/10 px-6 py-1.5 text-xs text-amber-700 dark:text-amber-400 shrink-0">
          <TriangleAlert className="h-3.5 w-3.5 shrink-0" />
          This shell runs as <strong className="font-semibold">root</strong> -- the agent itself always runs as a
          non-root user. Anything you do here has a wider blast radius than the agent's own permissions.
        </div>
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
          <div ref={containerRef} className="h-full w-full p-2" />
        )}
      </div>
    </div>
  );
}
