import React, { useEffect, useState } from "react";
import { api } from "../lib/api";
import { Bot, Settings, KeyRound, Archive, Terminal, Wrench, GitBranch, ListChecks, LogOut, Key, ArrowDownCircle } from "lucide-react";
import { cn, describeUpdate } from "../lib/utils";

// The brand mark: a hollow hex cell with a small honeycomb cluster inside
// it (one cell lit -- the active agent -- two dormant), plus a pair of
// thin wing arcs off the lit cell as the one literal "bee" cue. Entirely
// `currentColor`-driven off `text-accent` on the wrapping element, except
// the two dormant cells, which are the same color dimmed via opacity
// rather than a second hardcoded color.
function BeeMark({ className }) {
  return (
    <svg className={className} viewBox="0 0 100 100" role="img" aria-label="AgentHive">
      <polygon
        points="50,16 79.45,33 79.45,67 50,84 20.55,67 20.55,33"
        fill="none"
        stroke="currentColor"
        strokeWidth="4"
        strokeLinejoin="round"
      />
      <path d="M44,36 Q30,28 22,38" stroke="currentColor" strokeWidth="2.5" fill="none" strokeLinecap="round" />
      <path d="M56,36 Q70,28 78,38" stroke="currentColor" strokeWidth="2.5" fill="none" strokeLinecap="round" />
      <polygon
        points="36,51 43.79,55.5 43.79,64.5 36,69 28.21,64.5 28.21,55.5"
        fill="none"
        stroke="currentColor"
        strokeWidth="2.5"
        strokeLinejoin="round"
        opacity="0.35"
      />
      <polygon
        points="64,51 71.79,55.5 71.79,64.5 64,69 56.21,64.5 56.21,55.5"
        fill="none"
        stroke="currentColor"
        strokeWidth="2.5"
        strokeLinejoin="round"
        opacity="0.35"
      />
      <polygon points="50,31 57.79,35.5 57.79,44.5 50,49 42.21,44.5 42.21,35.5" fill="currentColor" />
    </svg>
  );
}

const NAV_ITEMS = [
  { id: "harness", label: "Harness", icon: Wrench, adminOnly: true },
  { id: "credentials", label: "Credentials", icon: KeyRound },
  { id: "api-keys", label: "API keys", icon: Key, authOnly: true },
  { id: "repositories", label: "Repositories", icon: GitBranch },
  { id: "saved-configs", label: "Saved configs", icon: Archive },
  { id: "settings", label: "Settings", icon: Settings, adminOnly: true },
];

// "Agents" isn't a flat nav item like Settings/Credentials -- it's a
// header plus a live, expanded-by-default list of every deployed
// instance underneath it, so picking one is a single click from
// anywhere in the app, not "go to Agents, then find it in the table".
// `active` is the full view object from App.jsx ({ type: "agents" } or
// { type: "agent", name, tab }), not just a bare id, since highlighting
// an instance row needs to know *which* instance, not just that the
// Agents section is active.
// Release tags (v1.2.3) link to their GitHub release; dev builds
// (sha-abc1234) and anything else are shown as plain text.
const RELEASES_URL = "https://github.com/vadimzharov/agenthive/releases/tag/";

function VersionLabel() {
  const [version, setVersion] = useState("");
  useEffect(() => {
    let cancelled = false;
    api.getVersion().then((v) => {
      if (!cancelled) setVersion(v);
    });
    return () => {
      cancelled = true;
    };
  }, []);
  if (!version) return null;
  const isRelease = /^v\d+\.\d+\.\d+/.test(version);
  const cls = "block truncate px-4 py-3 border-t border-border font-mono text-[11px] text-muted-foreground";
  return isRelease ? (
    <a
      href={RELEASES_URL + encodeURIComponent(version)}
      target="_blank"
      rel="noreferrer"
      title="AgentHive version -- open the release notes"
      className={cn(cls, "hover:text-foreground transition-colors")}
    >
      {version}
    </a>
  ) : (
    <span title="AgentHive version" className={cls}>
      {version}
    </span>
  );
}

export function Sidebar({ active, onNavigate, instances, user, onLogout, isAdmin, authMode }) {
  return (
    <aside className="sticky top-0 h-screen w-56 shrink-0 border-r border-border bg-muted/30 flex flex-col">
      <div className="flex items-center gap-2 px-4 py-5 border-b border-border">
        <BeeMark className="h-5 w-5 text-accent" />
        <h1 className="font-mono text-sm font-bold tracking-tight">AgentHive</h1>
      </div>
      <nav className="flex-1 p-2 space-y-1 overflow-y-auto">
        <button
          type="button"
          onClick={() => onNavigate({ type: "agents" })}
          className={cn(
            "flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium transition-colors",
            active.type === "agents"
              ? "bg-accent/10 text-accent"
              : "text-muted-foreground hover:bg-muted hover:text-foreground"
          )}
        >
          <Bot className="h-4 w-4" />
          Agents
        </button>
        {instances.map((inst) => {
          const name = inst.spec.name;
          const id = inst.spec.id;
          const isTask = inst.spec.mode === "task";
          const isActive = active.type === "agent" && active.id === id;
          const Icon = isTask ? ListChecks : Terminal;
          return (
            <button
              key={id}
              type="button"
              onClick={() => onNavigate({ type: "agent", id, tab: isTask ? "output" : "terminal" })}
              title={isTask ? `${name} — one-shot task` : name}
              className={cn(
                "flex w-full items-center gap-2.5 rounded-md py-1.5 pl-8 pr-3 text-sm transition-colors truncate min-w-0",
                isActive ? "bg-accent/10 text-accent" : "text-muted-foreground hover:bg-muted hover:text-foreground"
              )}
            >
              <Icon className="h-3.5 w-3.5 shrink-0" />
              <span className="truncate font-mono text-[13px]">{name}</span>
              {inst.updateAvailable && !isTask && (
                <span className="ml-auto shrink-0" title={`Update available — ${describeUpdate(inst.updateAvailable) ? describeUpdate(inst.updateAvailable) + ": " : ""}${inst.updateAvailable.reasons.join(", ")}`}>
                  <ArrowDownCircle className="h-3 w-3 text-amber-400" />
                </span>
              )}
            </button>
          );
        })}

        <div className="pt-2 space-y-1">
          {NAV_ITEMS.filter((item) => (!item.adminOnly || isAdmin) && (!item.authOnly || (authMode === "local" || authMode === "proxy"))).map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              onClick={() => onNavigate({ type: id })}
              className={cn(
                "flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium transition-colors",
                active.type === id
                  ? "bg-accent/10 text-accent"
                  : "text-muted-foreground hover:bg-muted hover:text-foreground"
              )}
            >
              <Icon className="h-4 w-4" />
              {label}
            </button>
          ))}
        </div>

        {/* User info / logout (auth.mode=local, issue #224) */}
        {/* In proxy mode there's no logout button — the proxy owns the session. */}
        {user && user.mode !== "none" && (
          <div className="px-2 pb-2 border-t border-border">
            {user.mode === "proxy" ? (
              <div className="px-3 py-2 text-sm text-muted-foreground">
                <span className="truncate block">{user.name || user.email}</span>
              </div>
            ) : (
              <button
                type="button"
                onClick={onLogout}
                className="flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium text-muted-foreground hover:bg-muted hover:text-foreground transition-colors"
              >
                <LogOut className="h-4 w-4" />
                <span className="truncate">{user.name}</span>
              </button>
            )}
          </div>
        )}
      </nav>
      <VersionLabel />
    </aside>
  );
}
