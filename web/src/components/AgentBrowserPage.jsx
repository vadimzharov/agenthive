import React from "react";

// Embeds an instance's browser sidecar (the in-pod Chromium's noVNC web
// UI) directly in the dashboard, reverse-proxied by AgentHive's backend
// (see internal/apiserver/browser.go) -- the proxy logs into the
// sidecar's own webauth with the instance's generated password, so the
// admin never sees its login page here, same as the terminal tab never
// shows ttyd's Basic-auth prompt. The instance's public browser URL (if
// a host is set) keeps its own login for anyone arriving directly --
// that password is one click away via the header's "Copy password"
// button (AgentPage.jsx).
//
// The iframe is sandboxed with an opaque origin (window.origin === null),
// preventing it from accessing the parent or making authenticated requests
// to AgentHive's API. A shim script is injected to handle sandbox-hostile
// APIs (navigator.serviceWorker, localStorage) that noVNC depends on.
//
// Pure content -- no header/back-button/loading chrome of its own, same
// contract as AgentTerminalPage/ShellPage.
export function AgentBrowserPage({ instance }) {
  const name = instance.spec.name;
  const id = instance.spec.id;
  const hasBrowser = instance.spec.capabilities?.browser != null;
  const isRunning = instance.phase === "Running";

  if (!hasBrowser) {
    return (
      <div className="max-w-xl mx-auto px-8 py-8">
        <p className="text-sm text-muted-foreground">
          This instance has no browser enabled -- turn on "Browser (Chromium)" when editing it to embed the
          in-pod browser here.
        </p>
      </div>
    );
  }

  if (!isRunning) {
    return (
      <div className="max-w-xl mx-auto px-8 py-8">
        <p className="text-sm text-muted-foreground">
          Not ready yet (phase: {instance.phase}
          {instance.message ? ` -- ${instance.message}` : ""}). The browser will load once the pod is running.
        </p>
      </div>
    );
  }

  return (
    <iframe
      key={id}
      sandbox="allow-scripts"
      src={`/api/instances/${encodeURIComponent(id)}/browser/`}
      title={`${name} browser`}
      className="w-full h-full border-0"
    />
  );
}
