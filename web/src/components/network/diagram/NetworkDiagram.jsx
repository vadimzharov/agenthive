import React, { useEffect, useState } from "react";
import { Bot, CircleAlert, CircleCheck, CircleMinus, CirclePlus, HelpCircle } from "lucide-react";
import { howToChange, lineExplanation, lineName, linePlaces, stateText, summarySentence } from "./diagramWords.js";

const stateStyle = {
  allowed: "text-emerald-400",
  partly: "text-sky-400",
  blocked: "text-muted-foreground",
  problem: "text-orange-400",
  ownerCanAdd: "text-violet-400",
};
const stateIcon = {
  allowed: CircleCheck, partly: CircleMinus, blocked: CircleMinus,
  problem: CircleAlert, ownerCanAdd: CirclePlus,
};
const sourceOrder = ["agenthive", "public", "agents", "cluster", "self", "others"];
const destinationOrder = ["internet", "private", "metadata", "cluster", "own", "kubernetes", "agenthive", "dns"];

function DiagramLine({ line, selected, onSelect, changedFrom }) {
  const state = stateStyle[line.state] ? line.state : "blocked";
  const Icon = stateIcon[state] || HelpCircle;
  const places = linePlaces(line);
  const detail = places.length ? places.join("; ") : line.canAdd?.length ? `Owner can add ${line.canAdd.join(" or ")}` : stateText(line.state);
  return (
    <button type="button" aria-expanded={selected} onClick={onSelect}
      className={`flex w-full min-h-[56px] items-center gap-3 rounded-lg border border-border bg-background/60 px-3 py-2 text-left transition-colors motion-reduce:transition-none hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring ${selected ? "ring-1 ring-current" : ""} ${stateStyle[state]}`}>
      <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
        <span className="min-w-0 flex-1">
        <span className="block text-xs font-semibold text-foreground">{lineName(line.id)}</span>
        <span className="block truncate text-xs">{detail}</span>
      </span>
      {changedFrom && <span className="shrink-0 rounded border border-amber-500/60 px-1.5 py-0.5 text-[10px] text-amber-400">was {stateText(changedFrom).toLowerCase()}</span>}
    </button>
  );
}

export function NetworkDiagram({ diagram, title, subject = "This agent", centerLabel, centerSubtitle = "Network policy rules", ciliumAvailable, status = "Rules applied", actions, savedDiagram, loading = false, error = "", onPartChange, part = "agent", parts }) {
  const [selectedId, setSelectedId] = useState("");
  const inLines = diagram?.in || [];
  const outLines = diagram?.out || [];
  const allLines = [...inLines, ...outLines];
  useEffect(() => {
    if (!allLines.some((line) => line.id === selectedId)) setSelectedId("");
  }, [diagram, selectedId]);
  const selected = allLines.find((line) => line.id === selectedId);
  const savedLines = [...(savedDiagram?.in || []), ...(savedDiagram?.out || [])];
  const byId = (lines, id) => lines.find((line) => line.id === id);
  const renderLine = (line, side) => {
    const saved = byId(side === "in" ? (savedDiagram?.in || []) : (savedDiagram?.out || []), line.id);
    const changedFrom = saved && saved.state !== line.state ? saved.state : "";
    return <DiagramLine key={line.id} line={line} selected={selectedId === line.id} changedFrom={changedFrom} onSelect={() => setSelectedId(selectedId === line.id ? "" : line.id)} />;
  };
  const sources = sourceOrder.map((id) => byId(inLines, id)).filter(Boolean);
  const destinations = destinationOrder.map((id) => byId(outLines, id)).filter(Boolean);
  return (
    <section className="space-y-4 rounded-xl border border-border bg-card p-4 sm:p-5" aria-label="Network access diagram">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <h2 className="text-base font-semibold" aria-live="polite">{title || summarySentence(diagram, subject)}</h2>
        <div className="flex items-center gap-2"><span className="rounded-full border border-border px-2.5 py-1 text-[10px] text-muted-foreground">{loading ? "Previewing…" : status}</span>{actions}</div>
      </div>
      {parts?.length > 1 && <div className="flex gap-1" role="group" aria-label="Network part">{parts.map((name) => <button type="button" key={name} onClick={() => onPartChange?.(name)} aria-pressed={part === name} className={`rounded-md border px-3 py-1.5 text-xs ${part === name ? "border-primary text-primary" : "border-border text-muted-foreground"}`}>{name[0].toUpperCase() + name.slice(1)}</button>)}</div>}
      {error && <p role="alert" className="text-sm text-orange-400">{error}</p>}
      <div className="grid gap-3 lg:grid-cols-[1fr_150px_1fr] lg:items-stretch">
        <div className="space-y-2"><p className="mb-2 text-xs text-muted-foreground">Who can connect in</p>{sources.map((line) => renderLine(line, "in"))}</div>
        <div className="flex min-h-28 items-center justify-center rounded-xl border border-amber-400/80 bg-amber-400/5 p-4 text-center lg:my-7">
          <div><Bot className="mx-auto mb-2 h-10 w-10 rounded-full bg-amber-400 p-2 text-black" aria-hidden="true" /><strong className="block text-sm">{centerLabel || (part === "agent" ? "Agent" : part[0].toUpperCase() + part.slice(1))}</strong><span className="mt-1 block text-xs text-muted-foreground">{centerSubtitle}</span></div>
        </div>
        <div className="space-y-2"><p className="mb-2 text-xs text-muted-foreground">Where it can connect</p>{destinations.map((line) => renderLine(line, "out"))}</div>
      </div>
      {selected && <div className="border-t border-border pt-3 text-sm" aria-live="polite"><h3 className="font-semibold">{lineName(selected.id)}: {stateText(selected.state)}</h3><p className="mt-1">{lineExplanation(selected)}</p><p className="mt-1">{howToChange(selected)}</p>{selected.presets?.length > 0 && <p className="mt-1 text-xs text-muted-foreground">Presets: {selected.presets.join(", ")}</p>}{selected.rules?.length > 0 && <p className="mt-1 break-words font-mono text-xs text-muted-foreground">Rules: {selected.rules.join(", ")}</p>}</div>}
      <p className="border-t border-border pt-3 text-xs text-muted-foreground">Shows what AgentHive’s rules allow, not a connection test. Rules work only if your cluster’s network plugin enforces NetworkPolicies.{ciliumAvailable === true ? " Cilium detected: host-name presets apply, but IP ranges do not reach pods in the cluster." : ciliumAvailable === false ? " Without Cilium, host-name presets do not apply; IP ranges can reach pod addresses when allowed." : ""}</p>
    </section>
  );
}
