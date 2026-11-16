import React, { useCallback, useEffect, useRef } from "react";
import { COPY_HINT, TUI_COPY_HINT, clipboardKeyHandler, registerOsc52 } from "../lib/terminalClipboard";

// ttyd creates its xterm.js Terminal (exposed as window.term) only after
// its own page has loaded, so poll briefly for it after the iframe's
// load event. Hooked terminals are remembered so a second load event (or
// ttyd reusing its Terminal across reconnects) never double-registers.
const hookedTerms = new WeakSet();

function hookTtydTerminal(iframe, isCancelled) {
  let tries = 0;
  const attempt = () => {
    if (isCancelled()) return;
    let win, term;
    try {
      win = iframe.contentWindow;
      term = win?.term;
    } catch {
      return; // Not same-origin (shouldn't happen -- it's proxied by us).
    }
    if (!term?.attachCustomKeyEventHandler || !term.parser) {
      if (++tries < 100) setTimeout(attempt, 100);
      return;
    }
    if (hookedTerms.has(term)) return;
    hookedTerms.add(term);
    // Ctrl+C with a selection copies instead of interrupting the agent
    // (ttyd already copies on select, so this mostly stops the ^C that
    // used to wipe Claude's input box), and OSC 52 clipboard writes from
    // the app -- opencode's own copy-on-release -- finally reach the
    // clipboard (issue #60).
    term.attachCustomKeyEventHandler(clipboardKeyHandler(term, win));
    registerOsc52(term, win);
  };
  attempt();
}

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
  const iframeRef = useRef(null);
  const cancelledRef = useRef(false);
  useEffect(() => {
    cancelledRef.current = false;
    return () => {
      cancelledRef.current = true;
    };
  }, []);
  const onLoad = useCallback(() => {
    if (iframeRef.current) hookTtydTerminal(iframeRef.current, () => cancelledRef.current);
  }, []);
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
    <div className="flex h-full flex-col">
      <div className="shrink-0 border-b border-border px-6 py-1 text-xs text-muted-foreground">
        {COPY_HINT}
        {alwaysHasTerminal ? "" : ` · ${TUI_COPY_HINT}`}
      </div>
      <iframe
        key={name}
        ref={iframeRef}
        onLoad={onLoad}
        allow="clipboard-write"
        src={`/api/instances/${encodeURIComponent(name)}/terminal/`}
        title={`${name} terminal`}
        className="w-full flex-1 border-0"
      />
    </div>
  );
}
