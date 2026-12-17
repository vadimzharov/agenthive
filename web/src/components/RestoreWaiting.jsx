import React, { useEffect, useRef, useState } from "react";
import { Loader2, RefreshCw } from "lucide-react";
import { advanceRestoreWait, RESTORE_WAIT_TIMEOUT_MS } from "../lib/restoreWait";

// Full-page waiting screen shown after a restore apply starts.
// The app shows this screen while the session flag is set, so clear it
// before leaving, or the next page load lands here again.
function leaveRestoreWait() {
  sessionStorage.removeItem("restoreWaiting");
  window.location.href = "/";
}

export function RestoreWaiting() {
  const [phase, setPhase] = useState("starting");
  const [attempts, setAttempts] = useState(0);
  const timerRef = useRef(null);
  const seenDownRef = useRef(false);
  const startedAtRef = useRef(Date.now());

  useEffect(() => {
    let cancelled = false;

    const poll = async () => {
      if (cancelled || phase === "timedout") return;
      let responseOk = false;
      try {
        const res = await fetch("/api/version", { cache: "no-store" });
        responseOk = res.ok;
      } catch {
        // Network failure means the old server has gone down.
      }
      if (cancelled) return;

      const result = advanceRestoreWait({ seenDown: seenDownRef.current }, responseOk);
      seenDownRef.current = result.seenDown;
      setAttempts((a) => a + 1);
      if (result.ready) {
        setPhase("ready");
        clearInterval(timerRef.current);
        timerRef.current = setTimeout(() => {
          leaveRestoreWait();
        }, 1500);
        return;
      }

      if (Date.now() - startedAtRef.current >= RESTORE_WAIT_TIMEOUT_MS) {
        setPhase("timedout");
        clearInterval(timerRef.current);
      } else {
        setPhase("waiting");
      }
    };

    poll();
    timerRef.current = setInterval(poll, 3000);
    return () => {
      cancelled = true;
      clearInterval(timerRef.current);
      clearTimeout(timerRef.current);
    };
  }, []);

  return (
    <div className="flex min-h-screen bg-background items-center justify-center">
      <div className="text-center max-w-md px-6">
        <RefreshCw className={`h-10 w-10 mx-auto text-accent mb-4 ${phase === "timedout" ? "" : "animate-spin"}`} />
        <h2 className="text-lg font-semibold mb-2">Restoring from backup…</h2>
        <p className="text-sm text-muted-foreground mb-4">
          AgentHive is restarting. Sign in again with a password from the backup.
        </p>
        {phase === "timedout" ? (
          <p className="text-sm text-muted-foreground">Still waiting. <button className="text-accent underline" onClick={leaveRestoreWait}>Reload</button></p>
        ) : (
          <div className="flex items-center justify-center gap-2 text-xs text-muted-foreground">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            <span>{phase === "ready" ? "AgentHive is back. Opening sign in…" : `Waiting for AgentHive to come back (${attempts} attempts)`}</span>
          </div>
        )}
      </div>
    </div>
  );
}
