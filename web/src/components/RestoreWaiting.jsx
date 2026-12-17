import React, { useEffect, useRef, useState } from "react";
import { Loader2, RefreshCw } from "lucide-react";

// Full-page waiting screen shown after a restore apply starts.
// Polls /api/version until AgentHive responds, then redirects to sign-in.
export function RestoreWaiting() {
  const [phase, setPhase] = useState("starting");
  const [attempts, setAttempts] = useState(0);
  const timerRef = useRef(null);

  useEffect(() => {
    let cancelled = false;

    const poll = async () => {
      if (cancelled) return;
      try {
        const res = await fetch("/api/version");
        if (res.ok) {
          // AgentHive is back up. Redirect to sign-in.
          setPhase("ready");
          clearInterval(timerRef.current);
          timerRef.current = setTimeout(() => {
            window.location.href = "/login";
          }, 1500);
          return;
        }
      } catch {
        // Server not available yet; keep polling.
      }
      if (!cancelled) {
        setAttempts((a) => a + 1);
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
        <RefreshCw className="h-10 w-10 animate-spin mx-auto text-accent mb-4" />
        <h2 className="text-lg font-semibold mb-2">Restoring from backup…</h2>
        <p className="text-sm text-muted-foreground mb-4">
          AgentHive is restarting. Sign in again with a password from the backup.
        </p>
        <div className="flex items-center justify-center gap-2 text-xs text-muted-foreground">
          <Loader2 className="h-3.5 w-3.5 animate-spin" />
          <span>Waiting for AgentHive to come back ({attempts} attempts)</span>
        </div>
      </div>
    </div>
  );
}
