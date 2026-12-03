import React, { useEffect, useRef } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { WebLinksAddon } from "@xterm/addon-web-links";
import "@xterm/xterm/css/xterm.css";
import { clipboardKeyHandler, copyOnSelect } from "../lib/terminalClipboard";
import { validateOpenUrl } from "../lib/openUrl";

// xterm.js bridged to one of the backend's exec WebSockets (internal/
// apiserver/shell.go's serveExecWebSocket protocol: JSON "stdin"/"resize"
// in, "stdout" out). Shared by the instance Shell tab (ShellPage.jsx) and
// the saved-config "Access files" page (ConfigFilesPage.jsx) -- they only
// differ in wsPath. Reconnects whenever wsPath changes; onStatus reports
// "connecting" | "open" | "closed".
export function ExecTerminal({ wsPath, onStatus, onUploadFiles, pendingInsert = "", onInsertSent }) {
  const containerRef = useRef(null);
  const onUploadFilesRef = useRef(onUploadFiles);
  onUploadFilesRef.current = onUploadFiles;
  const onStatusRef = useRef(onStatus);
  onStatusRef.current = onStatus;
  const pendingInsertRef = useRef(pendingInsert);
  pendingInsertRef.current = pendingInsert;
  const onInsertSentRef = useRef(onInsertSent);
  onInsertSentRef.current = onInsertSent;

  useEffect(() => {
    const setStatus = (s) => onStatusRef.current?.(s);
    setStatus("connecting");

    const term = new Terminal({ cursorBlink: true, convertEol: true });
    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);
    // @xterm/addon-web-links takes the click handler as its first
    // argument (constructor(handler?, options?)), not as an option.
    term.loadAddon(new WebLinksAddon((_ev, url) => {
      const valid = validateOpenUrl(url);
      if (valid) window.open(valid, "_blank", "noopener,noreferrer");
    }));
    term.open(containerRef.current);
    fitAddon.fit();
    term.focus();
    // Ctrl+C-with-selection copies, copy-on-select (issue #60) -- see
    // lib/terminalClipboard.js.
    term.attachCustomKeyEventHandler(clipboardKeyHandler(term));
    const selectionSub = copyOnSelect(term);
    const node = containerRef.current;
    const dragOverlay = document.createElement("div");
    dragOverlay.className = "pointer-events-none absolute inset-4 z-10 flex items-center justify-center rounded-lg border-2 border-dashed border-primary bg-background/90 text-sm text-foreground";
    dragOverlay.textContent = "Drop to upload to the agent's Data volume";
    node.classList.add("relative");
    const handleFiles = async (files) => {
      if (!files?.length || !onUploadFilesRef.current) return;
      try {
        const results = await onUploadFilesRef.current(files);
        const paths = results.map((result) => result.path);
        if (paths.length && ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: "stdin", data: `${paths.join(" ")} ` }));
        }
      } catch { /* AgentPage displays the upload error strip. */ }
    };
    const onDragOver = (event) => {
      if (Array.from(event.dataTransfer?.types || []).includes("Files")) event.preventDefault();
    };
    let dragDepth = 0;
    const onDragEnter = (event) => {
      if (Array.from(event.dataTransfer?.types || []).includes("Files")) { event.preventDefault(); dragDepth += 1; if (!dragOverlay.isConnected) node.appendChild(dragOverlay); }
    };
    const onDragLeave = () => { dragDepth = Math.max(0, dragDepth - 1); if (dragDepth === 0) dragOverlay.remove(); };
    const onDrop = (event) => {
      if (event.dataTransfer?.files?.length) { event.preventDefault(); dragDepth = 0; dragOverlay.remove(); void handleFiles(event.dataTransfer.files); }
    };
    const onPaste = (event) => {
      const files = Array.from(event.clipboardData?.files || []).filter((file) => file instanceof File);
      if (files.length) { event.preventDefault(); void handleFiles(files.map((f) => f.name ? f : new File([f], "pasted-image.png", { type: f.type }))); }
    };
    node.addEventListener("dragover", onDragOver);
    node.addEventListener("dragenter", onDragEnter);
    node.addEventListener("dragleave", onDragLeave);
    node.addEventListener("drop", onDrop);
    node.addEventListener("paste", onPaste, true);

    const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${proto}//${window.location.host}${wsPath}`);

    function sendResize() {
      ws.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
    }

    ws.onopen = () => {
      setStatus("open");
      sendResize();
      if (pendingInsertRef.current) { ws.send(JSON.stringify({ type: "stdin", data: `${pendingInsertRef.current} ` })); pendingInsertRef.current = ""; onInsertSentRef.current?.(); }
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
      node.removeEventListener("dragover", onDragOver);
      node.removeEventListener("dragenter", onDragEnter);
      node.removeEventListener("dragleave", onDragLeave);
      node.removeEventListener("drop", onDrop);
      node.removeEventListener("paste", onPaste, true);
      dataSub.dispose();
      selectionSub.dispose();
      resizeSub.dispose();
      ws.close();
      term.dispose();
    };
  }, [wsPath]);

  return <div ref={containerRef} className="h-full w-full p-2" />;
}
