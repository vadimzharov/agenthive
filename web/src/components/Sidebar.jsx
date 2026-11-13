import React from "react";
import { Bot, Settings, KeyRound, Archive, Terminal, SquareTerminal, Wrench } from "lucide-react";
import { cn } from "../lib/utils";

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
  { id: "settings", label: "Settings", icon: Settings },
  { id: "credentials", label: "Credentials", icon: KeyRound },
  { id: "saved-configs", label: "Saved configs", icon: Archive },
  { id: "harness", label: "Harness", icon: Wrench },
];

// "Agents" isn't a flat nav item like Settings/Credentials -- it's a
// header plus a live, expanded-by-default list of every deployed
// instance underneath it, so picking one is a single click from
// anywhere in the app, not "go to Agents, then find it in the table".
// `active` is the full view object from App.jsx ({ type: "agents" } or
// { type: "terminal", name }), not just a bare id, since highlighting an
// instance row needs to know *which* instance, not just that the
// Agents section is active.
export function Sidebar({ active, onNavigate, instances }) {
  return (
    <aside className="w-56 shrink-0 border-r border-border bg-muted/30 flex flex-col">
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
          const isTerminalActive = active.type === "terminal" && active.name === name;
          const isShellActive = active.type === "shell" && active.name === name;
          return (
            <div key={name} className="flex items-center gap-1 pl-8 pr-3">
              <button
                type="button"
                onClick={() => onNavigate({ type: "terminal", name })}
                title={`${name} -- agent terminal`}
                className={cn(
                  "flex flex-1 items-center gap-2.5 rounded-md py-1.5 text-sm transition-colors truncate min-w-0",
                  isTerminalActive
                    ? "bg-accent/10 text-accent"
                    : "text-muted-foreground hover:bg-muted hover:text-foreground"
                )}
              >
                <Terminal className="h-3.5 w-3.5 shrink-0" />
                <span className="truncate font-mono text-[13px]">{name}</span>
              </button>
              <button
                type="button"
                onClick={() => onNavigate({ type: "shell", name })}
                title={`${name} -- container shell`}
                className={cn(
                  "shrink-0 rounded-md p-1 transition-colors",
                  isShellActive
                    ? "bg-accent/10 text-accent"
                    : "text-muted-foreground hover:bg-muted hover:text-foreground"
                )}
              >
                <SquareTerminal className="h-3.5 w-3.5" />
              </button>
            </div>
          );
        })}

        <div className="pt-2 space-y-1">
          {NAV_ITEMS.map(({ id, label, icon: Icon }) => (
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
      </nav>
    </aside>
  );
}
