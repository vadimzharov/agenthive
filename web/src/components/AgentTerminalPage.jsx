import React, { useCallback, useEffect, useRef } from "react";
import { TTY_HINT, writeClipboard } from "../lib/terminalClipboard";

// Embeds an instance's own ttyd terminal directly in the dashboard,
// reverse-proxied by AgentHive's backend (see internal/apiserver/
// terminal.go) so the admin never needs the instance's own public
// URL/Ingress, or to separately log into ttyd's basic auth. Claude always
// has one (ttyd is its only UI); opencode only has one when its
// "Terminal (ttyd)" toggle is on (see values.yaml's opencodeTerminal) --
// opencode's own web UI is a different kind of thing entirely (a full
// app, not a terminal), never embedded here regardless.
//
// The iframe is sandboxed with an opaque origin (window.origin === null),
// preventing it from accessing the parent or making authenticated requests
// to AgentHive's API. Clipboard operations from the terminal are handled
// by an injected script that posts messages to the parent via postMessage.
//
// Pure content -- no header/back-button/loading chrome of its own. Those
// live in AgentPage.jsx, which hosts this as one of its tabs alongside
// ShellPage's content.
export function AgentTerminalPage({ instance }) {
  const name = instance.spec.name;
  const id = instance.spec.id;
  const iframeRef = useRef(null);
  const messageHandlerRef = useRef(null);

  useEffect(() => {
    // Listen for clipboard messages from the sandboxed iframe.
    const handler = (e) => {
      if (e.source !== iframeRef.current?.contentWindow) return;
      if (e.data && e.data.type === "ah-clipboard" && typeof e.data.text === "string" && e.data.text.length < 1048576) {
        writeClipboard(window, e.data.text);
      }
    };
    messageHandlerRef.current = handler;
    window.addEventListener("message", handler);
    return () => {
      window.removeEventListener("message", handler);
    };
  }, []);

  // Claude and Codex both wrap themselves in ttyd+tmux as their only UI
  // (no native web UI either way) -- opencode only has one when its
  // `terminal` capability is on. Read the capabilities map: the flat
  // opencodeTerminalEnabled field left the API in #468 (issue #538).
  const alwaysHasTerminal = instance.spec.agentType === "claude" || instance.spec.agentType === "codex";
  const hasTerminal = alwaysHasTerminal || instance.spec.capabilities?.terminal != null;
  const isRunning = instance.phase === "Running";

  if (!hasTerminal) {
    return (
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
    );
  }

  if (!isRunning) {
    return (
      <div className="max-w-xl mx-auto px-8 py-8">
        <p className="text-sm text-muted-foreground">
          Not ready yet (phase: {instance.phase}
          {instance.message ? ` -- ${instance.message}` : ""}). The terminal will load once the pod is running.
        </p>
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col">
      <div className="shrink-0 border-b border-border px-6 py-1 text-xs text-muted-foreground">
        {TTY_HINT}
      </div>
      <iframe
        key={id}
        ref={iframeRef}
        sandbox="allow-scripts"
        src={`/api/instances/${encodeURIComponent(id)}/terminal/`}
        title={`${name} terminal`}
        className="w-full flex-1 border-0"
      />
    </div>
  );
}
