import React, { useEffect, useState } from "react";
import { api } from "../lib/api";
import { Bot, Settings, KeyRound, Archive, Terminal, Wrench, GitBranch, ListChecks, LogOut, Key, ArrowDownCircle, Menu, X, Circle, BookOpen, FileText, PanelLeftClose, PanelLeftOpen, Container, LayoutTemplate, Network, Webhook, MessageSquare } from "lucide-react";
import { cn, describeUpdate } from "../lib/utils";
import { DOCS } from "../lib/docsLinks";
import { navItemVisible } from "../lib/authModes";
import { countOpen } from "../lib/chat.js";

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
  { id: "templates", label: "Templates", icon: LayoutTemplate },
  { id: "webhooks", label: "Webhooks", icon: Webhook, authOnly: true },
  { id: "harness", label: "Harness", icon: Wrench, adminOnly: true },
  { id: "images", label: "Images", icon: Container, adminOnly: true },
  { id: "credentials", label: "Credentials", icon: KeyRound },
  { id: "api-keys", label: "API keys", icon: Key, authOnly: true },
  { id: "repositories", label: "Repositories", icon: GitBranch },
  { id: "saved-configs", label: "Saved configs", icon: Archive },
  { id: "settings", label: "Settings", icon: Settings, adminOnly: true },
  { id: "network", label: "Network", icon: Network, adminOnly: true },
];

// Poll /api/chat every 15 s while the tab is visible to get the open
// question count for the sidebar badge. Returns { enabled, openCount }.
function useChatStatus() {
  const [status, setStatus] = useState({ enabled: false, openCount: 0 });

  useEffect(() => {
    let cancelled = false;
    let timer;

    const doFetch = async () => {
      try {
        const data = await api.getChatStatus();
        if (!cancelled) {
          setStatus({
            enabled: data.enabled === true,
            openCount: typeof data.openQuestions === "number" ? data.openQuestions : 0,
          });
        }
      } catch {
        // Chat unavailable — keep current state.
      }
    };

    const schedule = () => {
      if (timer) clearInterval(timer);
      if (document.visibilityState === "visible") {
        timer = setInterval(doFetch, 15000);
      }
    };

    doFetch();
    schedule();

    const onVisibility = () => {
      if (document.visibilityState === "visible") {
        doFetch();
        schedule();
      } else if (timer) {
        clearInterval(timer);
        timer = null;
      }
    };
    document.addEventListener("visibilitychange", onVisibility);

    return () => {
      cancelled = true;
      if (timer) clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, []);

  return status;
}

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

// Shared sidebar content -- used by both the inline desktop sidebar and
// the mobile drawer.  `onClose` is called when a nav action completes in
// drawer mode (to close the overlay).
function SidebarContent({ active, onNavigate, instances, user, onLogout, isAdmin, authMode, onClose, onToggleCollapsed, chatStatus }) {
  function handleNavigate(view) {
    onNavigate(view);
    onClose?.();
  }

  return (
    <>
      <div className="flex items-center gap-2 px-4 py-5 border-b border-border relative">
        {onClose && (
          <button
            type="button"
            onClick={onClose}
            className="absolute right-3 top-4 text-muted-foreground hover:text-foreground transition-colors"
            aria-label="Close menu"
          >
            <X className="h-5 w-5" />
          </button>
        )}
        <BeeMark className="h-5 w-5 text-accent" />
        <h1 className="font-mono text-sm font-bold tracking-tight flex-1">AgentHive</h1>
        {onToggleCollapsed && (
          <button type="button" onClick={onToggleCollapsed} aria-label="Collapse sidebar" aria-expanded="true" title="Collapse sidebar" className="text-muted-foreground hover:text-foreground">
            <PanelLeftClose className="h-4 w-4" />
          </button>
        )}
      </div>
      <nav className="flex-1 p-2 space-y-1 overflow-y-auto">
        <button
          type="button"
          onClick={() => handleNavigate({ type: "agents" })}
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
              onClick={() => handleNavigate({ type: "agent", id, tab: isTask ? "output" : "terminal" })}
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
              {inst.spec.stopped && !isTask && (
                <span className="ml-auto shrink-0" title="Stopped">
                  <Circle className="h-2.5 w-2.5 text-zinc-500" />
                </span>
              )}
            </button>
          );
        })}

        <div className="pt-2 space-y-1">
          {/* Chat — shown only when the chat service is enabled */}
          {chatStatus.enabled && (
            <button
              type="button"
              onClick={() => handleNavigate({ type: "chat" })}
              className={cn(
                "flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium transition-colors",
                active.type === "chat"
                  ? "bg-accent/10 text-accent"
                  : "text-muted-foreground hover:bg-muted hover:text-foreground"
              )}
            >
              <MessageSquare className="h-4 w-4" />
              Chat
              {chatStatus.openCount > 0 && (
                <span className="ml-auto shrink-0 inline-flex items-center justify-center h-5 min-w-5 px-1.5 rounded-full bg-accent/20 text-accent text-xs font-semibold" title={`${chatStatus.openCount} open question${chatStatus.openCount !== 1 ? "s" : ""}`}>
                  {chatStatus.openCount}
                </span>
              )}
            </button>
          )}
          {NAV_ITEMS.filter((item) => navItemVisible(item, authMode, isAdmin)).map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              onClick={() => handleNavigate({ type: id })}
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

        {/* User info and mode-specific logout */}
        {/* Proxy authentication leaves session ownership to the proxy. */}
        {user && user.mode !== "none" && (
          <div className="px-2 pb-2 border-t border-border">
            {user.mode === "proxy" ? (
              <div className="px-3 py-2 text-sm text-muted-foreground">
                <span className="truncate block">{user.name || user.email}</span>
              </div>
            ) : (
              <>
                <div className="px-3 py-2 text-sm text-muted-foreground">
                  <span className="truncate block">{user.name || user.email}</span>
                </div>
                <button
                  type="button"
                  onClick={() => { onLogout(); onClose?.(); }}
                  className="flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium text-muted-foreground hover:bg-muted hover:text-foreground transition-colors"
                >
                  <LogOut className="h-4 w-4" />
                  <span className="truncate">Sign out</span>
                </button>
              </>
            )}
          </div>
        )}
      </nav>
      <div className="px-2 py-1 space-y-0.5 border-t border-border">
        <a
          href={DOCS.index}
          target="_blank"
          rel="noopener"
          className="flex items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium text-muted-foreground hover:bg-muted hover:text-foreground transition-colors"
        >
          <BookOpen className="h-4 w-4" />
          Documentation
        </a>
        <a
          href={DOCS.apiReference}
          target="_blank"
          rel="noopener"
          className="flex items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium text-muted-foreground hover:bg-muted hover:text-foreground transition-colors"
        >
          <FileText className="h-4 w-4" />
          API reference
        </a>
      </div>
      <VersionLabel />
    </>
  );
}

export function Sidebar({ active, onNavigate, instances, user, onLogout, isAdmin, authMode, collapsed, onToggleCollapsed }) {
  const chatStatus = useChatStatus();
  if (collapsed) {
    return (
      <aside className="sidebar-desktop sticky top-0 h-screen w-10 shrink-0 border-r border-border bg-muted/30 flex flex-col items-center">
        <button type="button" onClick={onToggleCollapsed} aria-label="Expand sidebar" aria-expanded="false" title="Expand sidebar" className="mt-4 rounded p-2 text-muted-foreground hover:bg-muted hover:text-foreground">
          <PanelLeftOpen className="h-4 w-4" />
        </button>
      </aside>
    );
  }
  return (
    <aside className="sidebar-desktop sticky top-0 h-screen w-56 shrink-0 border-r border-border bg-muted/30 flex flex-col">
      <SidebarContent
        active={active}
        onNavigate={onNavigate}
        instances={instances}
        user={user}
        onLogout={onLogout}
        isAdmin={isAdmin}
        authMode={authMode}
        onToggleCollapsed={onToggleCollapsed}
        chatStatus={chatStatus}
      />
    </aside>
  );
}

// Mobile drawer: overlay sidebar with backdrop, opens/closes with state.
// Closes on navigation, backdrop click, and Escape key.
export function MobileDrawer({ open, onClose, active, onNavigate, instances, user, onLogout, isAdmin, authMode }) {
  const chatStatus = useChatStatus();
  useEffect(() => {
    if (!open) return;
    function handleKey(e) {
      if (e.key === "Escape") onClose();
    }
    document.addEventListener("keydown", handleKey);
    return () => document.removeEventListener("keydown", handleKey);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div
      className="sidebar-drawer sidebar-drawer-open"
      role="dialog"
      aria-modal="true"
      aria-label="Navigation menu"
      onClick={(e) => { if (e.target === e.currentTarget || e.target.classList.contains("sidebar-drawer-backdrop")) onClose(); }}
    >
      <div className="sidebar-drawer-backdrop" onClick={onClose} />
      <div className="sidebar-drawer-panel w-56 h-screen bg-background border-r border-border flex flex-col">
        <SidebarContent
          active={active}
          onNavigate={onNavigate}
          instances={instances}
          user={user}
          onLogout={onLogout}
          isAdmin={isAdmin}
          authMode={authMode}
          onClose={onClose}
          chatStatus={chatStatus}
        />
      </div>
    </div>
  );
}

// Compact top bar for narrow screens: brand mark + menu button.
export function MobileHeader({ onToggleDrawer, open }) {
  return (
    <div className="mobile-header flex items-center gap-2 px-4 py-3 border-b border-border bg-background absolute top-0 left-0 right-0 z-40">
      <button
        type="button"
        onClick={onToggleDrawer}
        className="text-muted-foreground hover:text-foreground transition-colors"
        aria-label="Open menu"
        aria-expanded={open ? "true" : "false"}
      >
        <Menu className="h-5 w-5" />
      </button>
      <BeeMark className="h-5 w-5 text-accent" />
      <h1 className="font-mono text-sm font-bold tracking-tight">AgentHive</h1>
    </div>
  );
}
