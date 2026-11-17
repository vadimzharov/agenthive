import React, { useState } from "react";
import { ArrowLeft, ExternalLink, KeyRound, Check } from "lucide-react";
import { Button } from "./ui/button";
import { PhaseBadge } from "./ui/badge";
import { cn } from "../lib/utils";
import { AgentTerminalPage } from "./AgentTerminalPage";
import { ShellPage } from "./ShellPage";
import { AgentBrowserPage } from "./AgentBrowserPage";
import { InstanceStatusPanel, stepSummary } from "./InstanceStatus";
import { api } from "../lib/api";

// Single full-bleed page for an instance, with TTY, Shell and (when the
// capability is enabled) Browser as tabs of the same page (see issues
// #13/#4) rather than separate sidebar destinations -- the sidebar just
// navigates here, and `tab` (sub-state of the "agent" view) decides
// which page's content renders below the shared header.
export function AgentPage({ instance, loading, tab, onTabChange, onBack }) {
  // Copy the browser sidecar's own web-UI password -- only relevant for
  // its PUBLIC URL (the embedded tab below is auto-logged-in by the
  // backend proxy; see browser.go). Same on-click-only fetch contract as
  // the instance table's "Copy password": never loaded with the page.
  const [copying, setCopying] = useState(false);
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState("");

  if (loading) {
    return (
      <div className="max-w-5xl mx-auto px-8 py-8">
        <p className="text-sm text-muted-foreground">Loading…</p>
      </div>
    );
  }

  if (!instance) {
    return (
      <div className="max-w-5xl mx-auto px-8 py-8">
        <p className="text-sm text-destructive mb-4">This instance no longer exists.</p>
        <Button variant="secondary" onClick={onBack}>
          <ArrowLeft className="h-4 w-4" /> Back to Agents
        </Button>
      </div>
    );
  }

  const name = instance.spec.name;
  const hasBrowser = instance.spec.browserEnabled === true;
  const tabs = [
    { id: "terminal", label: "TTY" },
    { id: "shell", label: "Shell" },
    ...(hasBrowser ? [{ id: "browser", label: "Browser" }] : []),
    { id: "status", label: "Status" },
  ];
  const activeTab = tabs.some((t) => t.id === tab) ? tab : "terminal";

  async function handleCopyBrowserPassword() {
    setCopyError("");
    setCopying(true);
    try {
      const pw = await api.getInstancePasswords(name);
      await navigator.clipboard.writeText(pw.browserPassword || "");
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch (err) {
      setCopyError(err.message);
    } finally {
      setCopying(false);
    }
  }

  // The header's right-side slot depends on the active tab: TTY offers
  // the instance's own public URL; Browser offers its public URL plus
  // the password that URL's own login page asks for (the embedded view
  // below needs neither -- the backend proxy handles both).
  let headerRight = <div />;
  if (activeTab === "terminal" && instance.url) {
    headerRight = (
      <a
        href={instance.url}
        target="_blank"
        rel="noreferrer"
        className="flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground"
      >
        Open in new tab <ExternalLink className="h-3 w-3" />
      </a>
    );
  } else if (activeTab === "browser") {
    headerRight = (
      <div className="flex items-center gap-3">
        {copyError && <span className="text-xs text-destructive">{copyError}</span>}
        <button
          type="button"
          onClick={handleCopyBrowserPassword}
          disabled={copying}
          title="Copy the browser web UI's own login password (username: admin) -- only needed for the public URL; this embedded view is signed in automatically"
          className="flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground disabled:opacity-50"
        >
          {copied ? <Check className="h-3 w-3" /> : <KeyRound className="h-3 w-3" />}
          {copied ? "Copied" : "Copy password"}
        </button>
        {instance.browserUrl && (
          <a
            href={instance.browserUrl}
            target="_blank"
            rel="noreferrer"
            className="flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground"
          >
            Open in new tab <ExternalLink className="h-3 w-3" />
          </a>
        )}
      </div>
    );
  }

  return (
    <div className="flex h-screen flex-col">
      <div className="flex items-center justify-between gap-4 border-b border-border px-6 py-3 shrink-0">
        <div className="flex items-center gap-3">
          <Button variant="ghost" size="sm" onClick={onBack}>
            <ArrowLeft className="h-3.5 w-3.5" /> Agents
          </Button>
          <span className="font-medium text-sm">{name}</span>
          {instance.spec.namespace && (
            <span className="font-mono text-xs text-muted-foreground" title="Kubernetes namespace">
              {instance.spec.namespace}
            </span>
          )}
          <PhaseBadge phase={instance.phase} title={[instance.message, stepSummary(instance)].filter(Boolean).join("\n")} />
        </div>

        <div className="flex items-center rounded-md bg-muted p-0.5">
          {tabs.map(({ id, label }) => (
            <button
              key={id}
              type="button"
              onClick={() => onTabChange(id)}
              className={cn(
                "rounded-[5px] px-3 py-1 text-xs font-medium transition-colors",
                activeTab === id ? "bg-background text-foreground shadow-sm" : "text-muted-foreground hover:text-foreground"
              )}
            >
              {label}
            </button>
          ))}
        </div>

        {headerRight}
      </div>

      <div className="flex-1 overflow-hidden">
        {activeTab === "terminal" && <AgentTerminalPage instance={instance} />}
        {activeTab === "shell" && <ShellPage instance={instance} />}
        {activeTab === "browser" && <AgentBrowserPage instance={instance} />}
        {activeTab === "status" && <InstanceStatusPanel instance={instance} />}
      </div>
    </div>
  );
}
