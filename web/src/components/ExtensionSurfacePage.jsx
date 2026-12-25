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
  React.useEffect(() => {
    if (!isRunning) return;
    let cancelled = false;
    fetch(proxyUrl, { method: "HEAD" })
      .then((r) => {
        if (!cancelled && r.status === 502) {
          setServiceMissing(true);
        }
      })
      .catch(() => { /* network error — iframe will handle it */ });
    return () => { cancelled = true; };
  }, [isRunning, proxyUrl]);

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
          This surface is not available yet. Run <strong>Update</strong> to create the required Service.
        </p>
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
