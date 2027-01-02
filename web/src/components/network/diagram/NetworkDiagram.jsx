import React, { useState } from "react";
import { Bot, Boxes, Cloud, Cpu, Globe2, HelpCircle, Hexagon, House, Link2, ListTree, Package, Shield } from "lucide-react";
import { howToChange, isInternetDirect, isLineChanged, isShown, lineDetail, lineExplanation, lineName, placeText, savedStateLabel, stateText, summarySentence } from "./diagramWords.js";
import "./diagram.css";

const COLORS = {
  allowed: "text-emerald-400",
  partly: "text-sky-400",
  blocked: "text-muted-foreground",
  problem: "text-orange-400",
  ownerCanAdd: "text-violet-400",
};
const SIGNS = { allowed: "✓", partly: "~", blocked: "×", ownerCanAdd: "+", problem: "!" };
const ICONS = { public: Link2, internet: Globe2, private: House, metadata: Cloud, agents: Bot, cluster: Boxes, agenthive: Hexagon, own: Package, kubernetes: Cpu, dns: ListTree };
const ORDER = { in: ["agenthive", "public", "agents", "cluster"], out: ["internet", "private", "metadata", "cluster", "own", "kubernetes", "agenthive", "dns"] };

function Sign({ state, className = "" }) {
  const solid = state === "allowed" || state === "partly" || state === "problem";
  return <span aria-hidden="true" className={`flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-current text-[11px] font-bold leading-none ${solid ? "net-sign-solid" : "bg-card"} ${className}`}><span>{SIGNS[state] || "?"}</span></span>;
}

// The line between a place and the agent box. Both sides point to where the connection goes.
function Connector({ state, hasProxy, lineId, isWide }) {
  const cut = state === "blocked" || state === "problem";
  const dots = cut || state === "ownerCanAdd";
  // The wider "around the proxy" lines are only for the internet-direct line on the right side
  const around = state === "problem" && isWide && lineId === "internet-direct";
  return (
    <span aria-hidden="true" className={`hidden items-center lg:flex ${isWide ? "w-52" : "w-20"} xl:w-56`}>
      <span className={`h-0.5 flex-1 ${cut ? "net-solid" : dots ? "net-dots" : "net-dash"} ${around ? "net-around-line" : ""}`} />
      <Sign state={state} />
      {hasProxy && <span className="mx-1 inline-flex shrink-0 items-center gap-1 rounded-md border border-current px-2 py-1 text-[11px] font-semibold"><Shield className="h-3 w-3" aria-hidden="true" />Proxy</span>}
      <span className={`h-0.5 flex-1 ${cut ? "net-dots opacity-50" : dots ? "net-dots" : "net-dash"} ${around ? "net-around-line" : ""}`} />
      {!cut && <span className="net-arrow" />}
    </span>
  );
}

function DiagramLine({ side, line, selected, onSelect, savedState, savedVia, presetNames, isWide }) {
  const state = COLORS[line.state] ? line.state : "blocked";
  const Icon = ICONS[line.id] || HelpCircle;
  const detail = lineDetail(side, line, presetNames);
  const hasProxy = line.via === "proxy";
  const isAround = isInternetDirect(line.id);
  // Compute saved state label for changes
  let changeLabel = null;
  if (savedState && isLineChanged(line.state, line.via, savedState, savedVia)) {
    changeLabel = savedStateLabel(savedState, savedVia);
  }
  return (
    <button type="button" aria-expanded={selected} onClick={onSelect} className={`group flex w-full items-center text-left focus-visible:outline-none ${side === "out" ? "lg:flex-row-reverse" : ""} ${COLORS[state]} ${isAround ? "net-around" : ""}`}>
      <span className={`flex min-h-[54px] min-w-0 flex-1 items-center gap-3 rounded-lg border bg-background px-3 py-2 group-hover:bg-muted/50 group-focus-visible:ring-2 group-focus-visible:ring-ring ${selected ? "border-current ring-1 ring-current" : "border-border"}`}>
        <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
        <span className="min-w-0 flex-1">
          <span className={`block text-[13px] font-semibold ${state === "blocked" ? "" : "text-foreground"}`}>{lineName(side, line.id, line.reason)}</span>
          <span className="block truncate text-xs" title={detail}>{detail}</span>
        </span>
        {changeLabel && <span className="shrink-0 rounded border border-amber-500/60 px-1.5 py-0.5 text-[10px] text-amber-400">was {changeLabel}</span>}
        <Sign state={line.state} className="lg:hidden" />
      </span>
      <Connector state={line.state} hasProxy={hasProxy} lineId={line.id} isWide={isWide} />
    </button>
  );
}

function Explanation({ side, line, presetNames }) {
  const how = howToChange(side, line);
  const places = line.places || [];
  return (
    <div className="max-w-3xl space-y-1 text-sm">
      <h4 className="font-semibold">{lineName(side, line.id, line.reason)}: {stateText(line.state)}</h4>
      <p>{lineExplanation(side, line, presetNames)}</p>
      {how && <p className="text-muted-foreground">{how}</p>}
      {places.length > 0 && <ul className="flex flex-wrap gap-1.5 pt-1">{places.map((place, index) => <li key={index} className="break-all rounded bg-muted px-1.5 py-0.5 font-mono text-xs text-muted-foreground">{placeText(place)}</li>)}</ul>}
    </div>
  );
}

export function NetworkDiagram({ diagram, savedDiagram, subject = "This agent", centerLabel, centerSubtitle, ciliumAvailable, status, preview = false, loading = false, error = "", actions, part = "agent", parts = [], onPartChange, presetNames = {} }) {
  const [selected, setSelected] = useState(null);
  const hasProxyLine = diagram?.out?.some((line) => line.via === "proxy");
  const lines = (side) => ORDER[side].map((id) => diagram?.[side]?.find((line) => line.id === id)).filter((line) => line && isShown(side, line.id));
  const current = selected && lines(selected.side).find((line) => line.id === selected.id);
  const column = (side) => lines(side).map((line) => {
    const saved = savedDiagram?.[side]?.find((item) => item.id === line.id);
    const savedStateVal = saved && saved.state !== line.state ? saved.state : "";
    const active = selected?.side === side && selected.id === line.id;
    return <DiagramLine key={line.id} side={side} line={line} selected={active} presetNames={presetNames} savedState={savedStateVal} savedVia={saved?.via} isWide={hasProxyLine} onSelect={() => setSelected(active ? null : { side, id: line.id })} />;
  });
  return (
    <section className="rounded-lg border border-border bg-card p-4 sm:p-5" aria-label="Network access">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <h3 className="min-w-0 flex-1 basis-72 text-base font-semibold" aria-live="polite">{summarySentence(diagram, subject)}</h3>
        <div className="flex items-center gap-2">{status && <span className={`rounded-full border px-2.5 py-1 text-[11px] ${preview ? "border-amber-400 text-amber-400" : "border-border text-muted-foreground"}`}>{loading ? "Updating…" : status}</span>}{actions}</div>
      </div>
      {error && <p role="alert" className="mt-2 text-sm text-orange-400">{error}</p>}
      <div className="mt-4 grid gap-4 lg:grid-cols-[minmax(0,1fr)_190px_minmax(0,1fr)] lg:gap-0">
        <div className="flex flex-col gap-2"><p className="text-xs text-muted-foreground">Who can connect in</p><div className="flex flex-1 flex-col justify-around gap-2">{column("in")}</div></div>
        <div className="flex flex-col items-center justify-center rounded-xl border border-amber-400 bg-amber-400/5 p-4 text-center">
          <span className="net-hexagon mb-3 flex h-14 w-12 items-center justify-center bg-amber-400 text-black"><Bot className="h-6 w-6" aria-hidden="true" /></span>
          <strong className="max-w-full break-words text-sm">{centerLabel}</strong>
          {centerSubtitle && <span className="mt-1 text-xs text-muted-foreground">{centerSubtitle}</span>}
          {parts.length > 1 && <div className="mt-2 w-full" role="group" aria-label="Show the rules for"><span className="text-xs text-muted-foreground">Show the rules for</span><div className="mt-2 flex gap-1.5 lg:flex-col">{parts.map((name) => <button key={name} type="button" onClick={() => onPartChange?.(name)} aria-pressed={part === name} className={`flex-1 rounded-md border px-2 py-1.5 text-xs capitalize ${part === name ? "border-amber-400 font-semibold text-amber-400" : "border-muted-foreground/40 text-muted-foreground hover:bg-muted"}`}>{name}</button>)}</div></div>}
        </div>
        <div className="flex flex-col gap-2"><p className="text-xs text-muted-foreground lg:text-right">Where it can connect</p><div className="flex flex-1 flex-col justify-around gap-2">{column("out")}</div></div>
      </div>
      <div className="mt-4 min-h-16 border-t border-border pt-3" aria-live="polite">
        {current ? <Explanation side={selected.side} line={current} presetNames={presetNames} /> : <p className="text-sm text-muted-foreground">Select any line to see why it’s allowed or blocked, and how to change it.</p>}
      </div>
      <p className="mt-3 border-t border-border pt-3 text-xs text-muted-foreground">Shows what AgentHive’s rules allow, not a connection test. {ciliumAvailable ? "Cilium detected." : "The rules work only if your cluster’s network plugin enforces NetworkPolicies."}</p>
    </section>
  );
}
