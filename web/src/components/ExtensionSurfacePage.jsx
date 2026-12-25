import React from "react";
import { RotateCw, Info } from "lucide-react";
import { agentReadyState } from "../lib/agentReady.js";

// Embeds an extension surface (web-share, etc.) proxied through AgentHive
// at /api/instances/{id}/surfaces/{capability}/{key}/. The iframe uses
// sandbox allow-scripts allow-downloads to give it an opaque origin,
// preventing it from accessing the parent or making authenticated requests
// to AgentHive's API.
//
// Pure content -- no header/back-button/loading chrome of its own, same
// contract as AgentTerminalPage/ShellPage/AgentBrowserPage.
export function ExtensionSurfacePage({ instance, surface }) {
  const id = instance.spec.id;
  const readiness = agentReadyState(instance);
  const isRunning = readiness.ready;
  const needsUpdate = instance.updateAvailable != null;
  const [iframeKey, setIframeKey] = React.useState(0);
  const [serviceMissing, setServiceMissing] = React.useState(false);

  // The proxy URL is always available for proxy surfaces, regardless of
  // whether there's an external URL.
  const proxyUrl = `/api/instances/${encodeURIComponent(id)}/surfaces/${encodeURIComponent(surface.capability)}/${encodeURIComponent(surface.key)}/`;

  // Probe the proxy to detect whether the upstream Service exists yet.
  // An agent that was created before proxy support (or hasn't been Updated)
  // may be running but still lack the Service — the proxy returns 502.
  const probeService = React.useCallback(() => {
    fetch(proxyUrl, { method: "HEAD" })
      .then((r) => {
        if (r.status !== 502) {
          // Service is reachable — clear the hint and force iframe reload.
          setServiceMissing(false);
          setIframeKey((k) => k + 1);
        }
      })
      .catch(() => { /* network error — keep hint visible */ });
  }, [proxyUrl]);

  // Initial probe on mount.
  React.useEffect(() => {
    if (!isRunning) return;
    probeService();
  }, [isRunning, probeService]);

  // While the hint is shown, poll every 5 seconds to check if the
  // Service has appeared (e.g. after the user runs Update).
  React.useEffect(() => {
    if (!serviceMissing || !isRunning) return;
    const id = setInterval(probeService, 5000);
    return () => clearInterval(id);
  }, [serviceMissing, isRunning, probeService]);

  if (!isRunning) {
    return (
      <div className="max-w-xl mx-auto px-8 py-8">
        <p className="text-sm text-muted-foreground">
          {readiness.message}
        </p>
        {needsUpdate && (
          <p className="text-sm text-muted-foreground mt-2">
            This surface needs an <strong>Update</strong> to work.
          </p>
        )}
      </div>
    );
  }

  if (serviceMissing) {
    return (
      <div className="max-w-xl mx-auto px-8 py-8">
        <p className="text-sm text-muted-foreground">
          This page isn't reachable yet. If the agent was created before AgentHive v0.10.2, run{" "}
          <strong>Update</strong>. Otherwise it may still be starting.
        </p>
        <button
          type="button"
          onClick={probeService}
          className="mt-3 inline-flex items-center gap-1 rounded-md bg-background px-3 py-1.5 text-xs font-medium text-muted-foreground shadow-sm ring-1 ring-input hover:text-foreground"
        >
          <RotateCw className="h-3 w-3" />
          Check again
        </button>
      </div>
    );
  }

  return (
    <div className="relative w-full h-full">
      <div className="absolute top-2 right-2 z-10 flex gap-1 items-center">
        {!surface.url ? (
          <span
            className="flex items-center gap-1 rounded-md bg-background/80 px-2 py-1 text-xs font-medium text-muted-foreground shadow-sm ring-1 ring-input"
            title="Absolute links and browser storage need the external URL (Connections menu)."
          >
            <Info className="h-3 w-3" />
          </span>
        ) : null}
        <button
          type="button"
          onClick={() => setIframeKey((k) => k + 1)}
          className="flex items-center gap-1 rounded-md bg-background/80 px-2 py-1 text-xs font-medium text-muted-foreground shadow-sm ring-1 ring-input hover:text-foreground"
          title="Reload"
        >
          <RotateCw className="h-3 w-3" />
          Reload
        </button>
      </div>
      <iframe
        key={iframeKey}
        sandbox="allow-scripts allow-downloads"
        src={proxyUrl}
        title={`${instance.spec.name} ${surface.label}`}
        className="h-full w-full border-0"
      />
    </div>
  );
}
