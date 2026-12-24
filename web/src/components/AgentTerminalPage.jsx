import React, { useCallback, useEffect, useRef, useState } from "react";
import { TTY_HINT, writeClipboard } from "../lib/terminalClipboard";
import { createTTYUploadMessageHandler } from "../lib/ttyUpload";
import { releaseEdge, sgrMouseRelease, terminalClipboardAction } from "../lib/terminalCopy";
import { validateOpenUrl } from "../lib/openUrl";
import { ConfirmDialog } from "./ui/confirm-dialog";
import { readTerminalSession, rememberTerminalSession, resolveTerminalSession } from "../lib/terminalSessionState";
import { cachedDefinition } from "../lib/agentDefinitions.js";
import { agentReadyState } from "../lib/agentReady.js";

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
  const iframeRefs = useRef(new Map());
  const activeTabRef = useRef("agent");
  const pendingInsertRef = useRef(pendingInsert);
  pendingInsertRef.current = pendingInsert;
  const dragRef = useRef({ active: false, count: 0 });
  const pointerDragRef = useRef(false);
  const pointerCellRef = useRef({ col: 1, row: 1 });
  const [, setDragVersion] = React.useState(0);
  const [notice, setNotice] = useState("");
  const [sessions, setSessions] = useState(["agent"]);
  const [activeSession, setActiveSession] = useState(() => readTerminalSession(id));
  const [sessionError, setSessionError] = useState("");
  const [closeTarget, setCloseTarget] = useState(null);
  activeTabRef.current = activeSession;

  useEffect(() => {
    setSessions(["agent"]);
    setActiveSession(readTerminalSession(id));
  }, [id]);
  useEffect(() => { rememberTerminalSession(id, activeSession); }, [id, activeSession]);

  const sessionsURL = `/api/instances/${encodeURIComponent(id)}/sessions`;
  useEffect(() => {
    let live = true;
    // Without a sessions list only the `agent` iframe is rendered, so a
    // saved tab must fall back to it on a failed fetch too, or the page
    // stays blank (#735).
    const fallBack = () => { if (live) setActiveSession((current) => resolveTerminalSession(current, ["agent"])); };
    fetch(sessionsURL).then((response) => response.ok ? response.json() : null).then((data) => {
      if (live && data?.sessions) {
        const nextSessions = ["agent", ...data.sessions.filter((session) => session !== "agent")];
        setSessions(nextSessions);
        setActiveSession((current) => resolveTerminalSession(current, nextSessions));
      } else fallBack();
    }).catch(fallBack);
    return () => { live = false; };
  }, [sessionsURL]);

  const createSession = async () => {
    setSessionError("");
    try {
      const response = await fetch(sessionsURL, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
      if (!response.ok) throw new Error(response.status === 409 ? "You can have up to four terminal tabs." : (await response.text()) || "Could not create a terminal tab");
      const { name: session } = await response.json();
      setSessions((current) => current.includes(session) ? current : [...current, session]);
      setActiveSession(session);
    } catch (error) { setSessionError(error.message || "Could not create a terminal tab"); }
  };

  const closeSession = async (session) => {
    setSessionError("");
    try {
      const response = await fetch(`${sessionsURL}/${encodeURIComponent(session)}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || "Could not close the terminal tab");
      const remaining = sessions.filter((item) => item !== session);
      setSessions(remaining);
      iframeRefs.current.delete(session);
      if (activeTabRef.current === session) setActiveSession(resolveTerminalSession("agent", remaining));
    } catch (error) { setSessionError(error.message || "Could not close the terminal tab"); }
  };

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
    const handler = (e) => {
      const frame = [...iframeRefs.current.values()].find((item) => item?.contentWindow === e.source);
      if (!frame) return;
      if (e.data?.type === "ah-term-ready") {
        if (pendingInsertRef.current && [...iframeRefs.current.entries()].find(([, item]) => item === frame)?.[0] === activeTabRef.current) { frame.contentWindow?.postMessage({ type: "ah-insert", text: pendingInsertRef.current }, "*"); pendingInsertRef.current = ""; onInsertSent?.(); }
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
      const uploadHandler = createTTYUploadMessageHandler({
        getSource: () => frame.contentWindow,
        instanceId: id,
        isFile: (item) => typeof File !== "undefined" && item instanceof File,
        uploadFiles: (_instanceId, files) => onUploadFiles?.(files) || Promise.resolve([]),
        postInsert: (text) => frame.contentWindow?.postMessage({ type: "ah-insert", text }, "*"),
        onDrag: (active, count) => { dragRef.current = { active, count }; setDragVersion((version) => version + 1); },
      });
      void uploadHandler(e);
    };
    window.addEventListener("message", handler);
    const release = (event) => {
      if (!pointerDragRef.current) return;
      if (event.type === "blur" && document.hasFocus()) return;
      const frame = iframeRefs.current.get(activeTabRef.current);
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
  const def = cachedDefinition(instance.spec.agentType);
  const alwaysHasTerminal = def?.interactive?.terminal === true && def?.interactive?.web !== true;
  const hasTerminal = alwaysHasTerminal || instance.spec.capabilities?.terminal != null;
  const readiness = agentReadyState(instance);
  const isRunning = readiness.ready;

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
          {readiness.message}
        </p>
      </div>
    );
  }

  return (
    <div className="relative flex h-full flex-col">
      <div className="terminal-session-row shrink-0 border-b border-border px-4 py-1.5">
        <div className="flex min-h-7 flex-wrap items-center justify-between gap-x-4 gap-y-1">
        <div className="flex flex-wrap items-center gap-2" role="tablist" aria-label="Terminal sessions">
          {sessions.map((session) => <div key={session} className={`flex items-center rounded border ${activeSession === session ? "border-primary bg-muted" : "border-border"}`}>
            <button type="button" role="tab" aria-selected={activeSession === session} className="px-3 py-1 text-sm" onClick={() => setActiveSession(session)}>{session}</button>
            {session !== "agent" && <button type="button" aria-label={`Close ${session} tab`} className="px-2 text-muted-foreground hover:text-foreground" onClick={() => setCloseTarget(session)}>×</button>}
          </div>)}
          <button type="button" className="rounded border border-border px-3 py-1 text-sm disabled:cursor-not-allowed disabled:opacity-50" disabled={sessions.length >= 4} title={sessions.length >= 4 ? "Up to 4 sessions per instance" : "Tabs share the same workspace and container memory. Create a new terminal tab."} onClick={() => void createSession()}>+</button>
        </div>
        <div className="flex items-center gap-3 text-xs text-muted-foreground">
          <button type="button" className="text-accent underline" onClick={copyHistory}>Copy pane history</button>
          <button type="button" aria-label="Terminal help" title={TTY_HINT} className="inline-flex h-5 w-5 items-center justify-center rounded-full border border-border font-semibold hover:text-foreground">?</button>
        </div>
        </div>
        {notice && <p role="status" className="mt-1 text-xs text-foreground">{notice}</p>}
        {sessionError && <p role="alert" className="mt-1 text-sm text-destructive">{sessionError}</p>}
      </div>
      <ConfirmDialog
        open={closeTarget !== null}
        onOpenChange={(open) => { if (!open) setCloseTarget(null); }}
        title={`Close tab "${closeTarget}"?`}
        description="This ends the agent running in this tab. Its files stay in the workspace; other tabs keep running."
        confirmLabel="Close tab"
        onConfirm={async () => { const target = closeTarget; setCloseTarget(null); await closeSession(target); }}
      />
      {dragRef.current.active && (
        <div className="pointer-events-none absolute inset-x-4 top-12 bottom-4 z-10 flex items-center justify-center rounded-lg border-2 border-dashed border-primary bg-background/90 text-sm text-foreground">
          Drop {dragRef.current.count ? `${dragRef.current.count} file${dragRef.current.count === 1 ? "" : "s"}` : "files"} to upload to the agent's uploads directory · up to 10 files per batch
        </div>
      )}
      {sessions.map((session) => <iframe
        key={`${id}-${session}`}
        ref={(frame) => { if (frame) iframeRefs.current.set(session, frame); else iframeRefs.current.delete(session); }}
        sandbox="allow-scripts"
        src={`/api/instances/${encodeURIComponent(id)}/terminal/?arg=${encodeURIComponent(session)}`}
        title={`${name} ${session} terminal`}
        className={`w-full flex-1 border-0 ${activeSession === session ? "" : "hidden"}`}
        style={activeSession === session ? undefined : { display: "none" }}
      />)}
    </div>
  );
}
