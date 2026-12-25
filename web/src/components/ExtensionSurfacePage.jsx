import React from "react";
import { RotateCw } from "lucide-react";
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
  const [iframeKey, setIframeKey] = React.useState(0);

  // The proxy URL is always available for proxy surfaces, regardless of
  // whether there's an external URL.
  const proxyUrl = `/api/instances/${encodeURIComponent(id)}/surfaces/${encodeURIComponent(surface.capability)}/${encodeURIComponent(surface.key)}/`;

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
    <div className="relative w-full h-full">
      <div className="absolute top-2 right-2 z-10 flex gap-1">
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
