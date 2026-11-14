import React from "react";

// Embeds an instance's own ttyd terminal directly in the dashboard,
// reverse-proxied by AgentHive's backend (see internal/apiserver/
// terminal.go) so the admin never needs the instance's own public
// URL/Ingress, or to separately log into ttyd's basic auth. Claude always
// has one (ttyd is its only UI); opencode only has one when its
// "Terminal (ttyd)" toggle is on (see values.yaml's opencodeTerminal) --
// opencode's own web UI is a different kind of thing entirely (a full
// app, not a terminal), never embedded here regardless.
//
// Pure content -- no header/back-button/loading chrome of its own. Those
// live in AgentPage.jsx, which hosts this as one of its tabs alongside
// ShellPage's content.
export function AgentTerminalPage({ instance }) {
  const name = instance.spec.name;
  // Claude and Codex both wrap themselves in ttyd+tmux as their only UI
  // (no native web UI either way) -- opencode only has one when its own
  // separate "Terminal (ttyd)" toggle is on.
  const alwaysHasTerminal = instance.spec.agentType === "claude" || instance.spec.agentType === "codex";
  const hasTerminal = alwaysHasTerminal || instance.spec.opencodeTerminalEnabled === true;
  const isRunning = instance.phase === "Running";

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
          Not ready yet (phase: {instance.phase}
          {instance.message ? ` -- ${instance.message}` : ""}). The terminal will load once the pod is running.
        </p>
      </div>
    );
  }

  return (
    <iframe
      key={name}
      src={`/api/instances/${encodeURIComponent(name)}/terminal/`}
      title={`${name} terminal`}
      className="w-full h-full border-0"
    />
  );
}
