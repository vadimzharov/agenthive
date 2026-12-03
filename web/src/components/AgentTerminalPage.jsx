import React, { useCallback, useEffect, useRef, useState } from "react";
import { TTY_HINT, writeClipboard } from "../lib/terminalClipboard";
import { createTTYUploadMessageHandler } from "../lib/ttyUpload";
import { releaseEdge, sgrMouseRelease, terminalClipboardAction } from "../lib/terminalCopy";
import { validateOpenUrl } from "../lib/openUrl";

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
export function AgentTerminalPage({ instance, onUploadFiles, pendingInsert = "", onInsertSent }) {
  const name = instance.spec.name;
  const id = instance.spec.id;
  const iframeRef = useRef(null);
  const terminalReadyRef = useRef(false);
  const pendingInsertRef = useRef(pendingInsert);
  pendingInsertRef.current = pendingInsert;
  const messageHandlerRef = useRef(null);
  const dragRef = useRef({ active: false, count: 0 });
  const pointerDragRef = useRef(false);
  const pointerCellRef = useRef({ col: 1, row: 1 });
  const [, setDragVersion] = React.useState(0);
  const [notice, setNotice] = useState("");

  const copyHistory = async () => {
    try {
      const response = await fetch(`/api/instances/${encodeURIComponent(id)}/terminal-history`);
      if (!response.ok) throw new Error((await response.text()) || "Could not read terminal history");
      const text = await response.text();
      if (response.headers.get("X-AgentHive-Truncated") === "true") setNotice("Copied newest 8 MiB of pane history");
      try {
        await window.navigator.clipboard.writeText(text);
        if (response.headers.get("X-AgentHive-Truncated") !== "true") setNotice("Pane history copied");
      } catch {
        const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
        const link = document.createElement("a"); link.href = url; link.download = "terminal-history.txt"; link.click(); URL.revokeObjectURL(url);
        setNotice("Clipboard unavailable; downloaded terminal-history.txt");
      }
    } catch (error) { setNotice(error.message || "Could not copy pane history"); }
  };

  useEffect(() => {
    // Listen for clipboard messages from the sandboxed iframe.
    const handleUploadMessage = createTTYUploadMessageHandler({
      getSource: () => iframeRef.current?.contentWindow,
      instanceId: id,
      isFile: (item) => typeof File !== "undefined" && item instanceof File,
      uploadFiles: (_instanceId, files) => onUploadFiles?.(files) || Promise.resolve([]),
      postInsert: (text) => iframeRef.current?.contentWindow?.postMessage({ type: "ah-insert", text }, "*"),
      onDrag: (active, count) => { dragRef.current = { active, count }; setDragVersion((version) => version + 1); },
    });
    const handler = (e) => {
      if (e.source !== iframeRef.current?.contentWindow) return;
      if (e.data?.type === "ah-term-ready") {
        terminalReadyRef.current = true;
        if (pendingInsertRef.current) { iframeRef.current?.contentWindow?.postMessage({ type: "ah-insert", text: pendingInsertRef.current }, "*"); pendingInsertRef.current = ""; onInsertSent?.(); }
      }
      if (e.data?.type === "ah-pointer") {
        if (e.data.phase === "down") pointerDragRef.current = true;
        else if (e.data.phase === "up") pointerDragRef.current = false;
        if (Number.isFinite(e.data.col) && Number.isFinite(e.data.row)) {
          pointerCellRef.current = { col: e.data.col, row: e.data.row };
        }
      }
      if (e.data && e.data.type === "ah-clipboard" && typeof e.data.text === "string") {
        if (terminalClipboardAction(e.data.text) === "history") setNotice("Selection is too large to copy; use Copy pane history");
        else void writeClipboard(window, e.data.text).then((ok) => { if (!ok) setNotice("Couldn't copy to the clipboard"); });
      }
      if (e.data && e.data.type === "ah-open-url" && typeof e.data.url === "string") {
        var url = validateOpenUrl(e.data.url);
        if (url) window.open(url, "_blank", "noopener,noreferrer");
      }
      void handleUploadMessage(e);
    };
    messageHandlerRef.current = handler;
    window.addEventListener("message", handler);
    const release = (event) => {
      if (!pointerDragRef.current) return;
      if (event.type === "blur" && document.hasFocus()) return;
      const frame = iframeRef.current;
      if (!frame) return;
      const rect = frame.getBoundingClientRect();
      const edge = releaseEdge(rect, event.clientY);
      const { col, row } = pointerCellRef.current;
      frame.contentWindow?.postMessage({ type: "ah-release", edge, sgr: sgrMouseRelease(col, row) }, "*");
      pointerDragRef.current = false;
    };
    window.addEventListener("mouseup", release);
    window.addEventListener("blur", release);
    return () => {
      window.removeEventListener("message", handler);
      window.removeEventListener("mouseup", release);
      window.removeEventListener("blur", release);
    };
  }, [id, onUploadFiles, onInsertSent]);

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
    <div className="relative flex h-full flex-col">
      <div className="shrink-0 border-b border-border px-6 py-1 text-xs text-muted-foreground">
        {TTY_HINT} · <button type="button" className="text-accent underline" onClick={copyHistory}>Copy pane history</button>
        {notice && <span role="status" className="ml-3 text-foreground">{notice}</span>}
      </div>
      {dragRef.current.active && (
        <div className="pointer-events-none absolute inset-x-4 top-12 bottom-4 z-10 flex items-center justify-center rounded-lg border-2 border-dashed border-primary bg-background/90 text-sm text-foreground">
          Drop {dragRef.current.count ? `${dragRef.current.count} file${dragRef.current.count === 1 ? "" : "s"}` : "files"} to upload to the agent's uploads directory · up to 10 files per batch
        </div>
      )}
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
