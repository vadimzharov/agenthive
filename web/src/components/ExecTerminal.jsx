import React, { useEffect, useRef } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { clipboardKeyHandler, copyOnSelect } from "../lib/terminalClipboard";

// xterm.js bridged to one of the backend's exec WebSockets (internal/
// apiserver/shell.go's serveExecWebSocket protocol: JSON "stdin"/"resize"
// in, "stdout" out). Shared by the instance Shell tab (ShellPage.jsx) and
// the saved-config "Access files" page (ConfigFilesPage.jsx) -- they only
// differ in wsPath. Reconnects whenever wsPath changes; onStatus reports
// "connecting" | "open" | "closed".
export function ExecTerminal({ wsPath, onStatus }) {
  const containerRef = useRef(null);
  const onStatusRef = useRef(onStatus);
  onStatusRef.current = onStatus;

  useEffect(() => {
    const setStatus = (s) => onStatusRef.current?.(s);
    setStatus("connecting");

    const term = new Terminal({ cursorBlink: true, convertEol: true });
    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);
    term.open(containerRef.current);
    fitAddon.fit();
    term.focus();
    // Ctrl+C-with-selection copies, copy-on-select (issue #60) -- see
    // lib/terminalClipboard.js.
    term.attachCustomKeyEventHandler(clipboardKeyHandler(term));
    const selectionSub = copyOnSelect(term);

    const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${proto}//${window.location.host}${wsPath}`);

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
      selectionSub.dispose();
      resizeSub.dispose();
      ws.close();
      term.dispose();
    };
  }, [wsPath]);

  return <div ref={containerRef} className="h-full w-full p-2" />;
}
