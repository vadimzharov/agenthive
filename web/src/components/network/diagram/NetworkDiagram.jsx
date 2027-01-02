import React, { useState } from "react";
import { Bot, Boxes, Cloud, Cpu, Globe2, HelpCircle, Hexagon, House, Link2, ListTree, Package, Shield } from "lucide-react";
import { aroundSentence, changeText, howToChange, isShown, lineDetail, lineExplanation, lineName, lineTitle, ORDER, placeText, summarySentence } from "./diagramWords.js";
import "./diagram.css";

const COLORS = {
  allowed: "text-emerald-400",
  partly: "text-sky-400",
  blocked: "text-muted-foreground",
  problem: "text-orange-400",
  ownerCanAdd: "text-violet-400",
};
const SIGNS = { allowed: "✓", partly: "~", blocked: "×", ownerCanAdd: "+", problem: "!" };
const ICONS = { public: Link2, internet: Globe2, "internet-direct": Globe2, private: House, metadata: Cloud, agents: Bot, cluster: Boxes, agenthive: Hexagon, own: Package, kubernetes: Cpu, dns: ListTree };

function Sign({ state, className = "" }) {
  const solid = state === "allowed" || state === "partly" || state === "problem";
  return <span aria-hidden="true" className={`flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-current text-[11px] font-bold leading-none ${solid ? "net-sign-solid" : "bg-card"} ${className}`}><span>{SIGNS[state] || "?"}</span></span>;
}

// The line between a place and the agent box. Both sides point to where the connection goes.
function Connector({ line, wide }) {
  const { state } = line;
  const around = line.id === "internet-direct"; // open, but shown as a problem
  const cut = state === "blocked" || (state === "problem" && !around);
  const dots = cut || state === "ownerCanAdd";
  return (
    <span aria-hidden="true" className={`hidden shrink-0 items-center lg:flex ${wide ? "w-36 xl:w-52" : "w-20 xl:w-24"}`}>
      <span className={`h-0.5 ${wide ? "w-7 shrink-0" : "flex-1"} ${cut ? "net-solid" : dots ? "net-dots" : "net-dash"}`} />
      <Sign state={state} />
      {line.via === "proxy" && <>
        <span className={`h-0.5 w-3 shrink-0 xl:w-6 ${cut ? "net-dots opacity-50" : "net-dash"}`} />
        <span className="inline-flex shrink-0 items-center gap-1 rounded-md border border-current px-1.5 py-1.5 text-xs font-semibold xl:px-4"><Shield className="hidden h-3 w-3 xl:block" /><span className="text-foreground">Proxy</span></span>
      </>}
      <span className={`h-0.5 flex-1 ${cut ? "net-dots opacity-50" : dots ? "net-dots" : "net-dash"}`} />
      {!cut && <span className="net-arrow" />}
    </span>
  );
}

// change is "was …" or "new" for a line that an unsaved change affects.
function DiagramLine({ side, line, selected, onSelect, change, presetNames, wide }) {
  const state = COLORS[line.state] ? line.state : "blocked";
  const Icon = ICONS[line.id] || HelpCircle;
  const detail = lineDetail(side, line, presetNames);
  return (
    <button type="button" aria-expanded={selected} onClick={onSelect} className={`group flex w-full items-center text-left focus-visible:outline-none ${side === "out" ? "lg:flex-row-reverse" : ""} ${COLORS[state]}`}>
      <span className={`flex min-h-[54px] min-w-0 flex-1 items-center gap-3 rounded-lg border bg-background px-3 py-2 group-hover:bg-muted/50 group-focus-visible:ring-2 group-focus-visible:ring-ring ${selected ? "border-current ring-1 ring-current" : "border-border"}`}>
        <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
        <span className="min-w-0 flex-1">
          <span className={`block text-[13px] font-semibold ${state === "blocked" ? "" : "text-foreground"}`}>{lineName(side, line.id, line.reason)}</span>
          <span className={`block text-xs ${wide ? "break-words" : "truncate"}`} title={detail}>{detail}</span>
        </span>
        {change && <span className="shrink-0 rounded border border-amber-500/60 px-1.5 py-0.5 text-[10px] text-amber-400">{change}</span>}
        <Sign state={line.state} className="lg:hidden" />
      </span>
      <Connector line={line} wide={wide} />
    </button>
  );
}

function Explanation({ side, line, presetNames, proxied, part }) {
  const how = howToChange(side, line);
  const places = line.places || [];
  return (
    <div className="max-w-3xl space-y-1 text-sm">
      <h4 className="font-semibold">{lineTitle(side, line, presetNames)}</h4>
      <p>{lineExplanation(side, line, presetNames, { proxied, part })}</p>
      {how && <p className="text-muted-foreground">{how}</p>}
      {places.length > 0 && <ul className="flex flex-wrap gap-1.5 pt-1">{places.map((place, index) => <li key={index} className="break-all rounded bg-muted px-1.5 py-0.5 font-mono text-xs text-muted-foreground">{placeText(place)}</li>)}</ul>}
    </div>
  );
}

export function NetworkDiagram({ diagram, savedDiagram, subject = "This agent", centerLabel, centerSubtitle, ciliumAvailable, status, preview = false, loading = false, error = "", actions, part = "agent", parts = [], onPartChange, presetNames = {} }) {
  const [selected, setSelected] = useState(null);
  const proxied = !!diagram?.out?.some((line) => line.via === "proxy");
  const around = aroundSentence(diagram, subject);
  const lines = (side) => ORDER[side].map((id) => diagram?.[side]?.find((line) => line.id === id)).filter((line) => line && isShown(side, line.id));
  const current = selected && lines(selected.side).find((line) => line.id === selected.id);
  const column = (side) => lines(side).map((line) => {
    const change = savedDiagram?.[side] ? changeText(line, savedDiagram[side].find((item) => item.id === line.id)) : "";
    const active = selected?.side === side && selected.id === line.id;
    return <DiagramLine key={line.id} side={side} line={line} selected={active} presetNames={presetNames} change={change} wide={proxied && side === "out"} onSelect={() => setSelected(active ? null : { side, id: line.id })} />;
  });
  return (
    <section className="rounded-lg border border-border bg-card p-4 sm:p-5" aria-label="Network access">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <h3 className="min-w-0 flex-1 basis-72 text-base font-semibold" aria-live="polite">{summarySentence(diagram, subject)}{around && <span className="text-orange-400"> {around}</span>}</h3>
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
        {current ? <Explanation side={selected.side} line={current} presetNames={presetNames} proxied={proxied} part={part} /> : <p className="text-sm text-muted-foreground">Select any line to see why it’s allowed or blocked, and how to change it.</p>}
      </div>
      <p className="mt-3 border-t border-border pt-3 text-xs text-muted-foreground">Shows what AgentHive’s rules allow, not a connection test. {ciliumAvailable ? "Cilium detected." : "The rules work only if your cluster’s network plugin enforces NetworkPolicies."}</p>
    </section>
  );
}
