import React, { useEffect, useState } from "react";
import { api } from "../lib/api";
import { Button } from "./ui/button";
import { ExecTerminal } from "./ExecTerminal";
import { workspaceViewState } from "../lib/workspace.js";

export function WorkspacePage({ instance }) {
  const [status, setStatus] = useState(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [connection, setConnection] = useState("closed");
  const [isEphemeral, setIsEphemeral] = useState(false);
  const id = instance.spec.id;
  useEffect(() => {
    let alive = true;
    const refresh = () => api.getWorkspace(id).then((value) => { if (alive) { setStatus(value); setError(""); } }).catch((e) => {
      if (!alive) return;
      if (e.status === 409 && /ephemeral|temporary/i.test(e.message)) {
        setIsEphemeral(true);
        setError("");
      } else {
        setIsEphemeral(false);
        setError(e.status === 409 ? "The workspace volume is gone or unavailable." : e.message);
      }
    });
    refresh();
    const timer = setInterval(refresh, 5000);
    return () => { alive = false; clearInterval(timer); };
  }, [id]);
  async function act(fn) {
    setBusy(true); setError("");
    try { setStatus(await fn(id)); } catch (e) {
      if (e.status === 409 && /ephemeral|temporary/i.test(e.message)) {
        setIsEphemeral(true);
        setError("");
      } else {
        setError(e.message);
      }
    }
    finally { setBusy(false); }
  }
  const view = workspaceViewState(status);
  if (isEphemeral) {
    return <div className="flex h-full min-h-0 flex-col gap-3 p-4">
      <div className="flex flex-wrap items-center gap-3">
        <strong>Workspace</strong>
      </div>
      <p className="text-sm text-muted-foreground">This task used a temporary workspace; it was deleted when the task ended.</p>
    </div>;
  }
  return <div className="flex h-full min-h-0 flex-col gap-3 p-4">
    <div className="flex flex-wrap items-center gap-3">
      <strong>Workspace</strong>
      <span className="text-sm text-muted-foreground">A temporary shell on this task&apos;s workspace, with its credentials. Closes after 30 min idle.</span>
      {view === "closed" ? <Button disabled={busy} onClick={() => act(api.openWorkspace)}>Open workspace</Button> : <>
        <span className="text-sm text-muted-foreground">{status.status === "starting" ? "Starting…" : `Shell ${connection}`}</span>
        <span className="text-sm text-muted-foreground">Closes at {new Date(status.closesAt).toLocaleTimeString()}</span>
        <span className="text-sm text-muted-foreground">{status.activeExecSessions ? "Idle timer paused while shell is attached" : `Idle expiry in ${Math.ceil(status.idleSecondsRemaining / 60)} min`}</span>
        <Button variant="secondary" disabled={busy} onClick={() => act(api.closeWorkspace)}>Close</Button>
      </>}
    </div>
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    {status?.credentials && <p className="text-xs text-muted-foreground">Env: {status.credentials.env.join(", ") || "none"} · SSH: {status.credentials.ssh.join(", ") || "none"} · Registry: {status.credentials.registry.join(", ") || "none"}</p>}
    {status?.podReady && <div className="min-h-0 flex-1 rounded border"><ExecTerminal wsPath={`/api/instances/${encodeURIComponent(id)}/workspace/shell`} onStatus={setConnection} /></div>}
  </div>;
}
