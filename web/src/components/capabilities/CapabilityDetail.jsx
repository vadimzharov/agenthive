import React from "react";
import { ChevronRight, AlertTriangle, AlertCircle, Info } from "lucide-react";
import { Card } from "../ui/card";
import { cn } from "../../lib/utils";
import { DefinitionBanners } from "./DefinitionBanners";

function Chip({ children, className = "" }) {
  return <span className={`inline-flex rounded-full border border-border px-2 py-0.5 text-[10px] font-medium capitalize text-muted-foreground ${className}`}>{children}</span>;
}

export function CapabilityDetail({ capability, instances = [], onBack, activeTab, onTabChange, children, definitionStatus, onDefinitionStatusChange, onReset }) {
  if (!capability) return <p className="py-5 text-sm text-muted-foreground">Loading…</p>;
  const tabs = [
    { id: "overview", label: "Overview" },
    { id: "fleet-settings", label: "Fleet settings" },
    ...(capability.tier === "extension" ? [{ id: "definition", label: "Definition" }] : []),
    ...(capability.skill ? [{ id: "skill", label: "Skill" }] : []),
    { id: "agents", label: "Agents" },
  ];
  const statusPill = definitionStatus ? (
    definitionStatus.newerBuiltInAvailable ? <Chip className="border-amber-500/40 text-amber-400">Newer built-in</Chip> :
    definitionStatus.modified ? <Chip className="border-sky-500/40 text-sky-400">Edited</Chip> :
    !definitionStatus.valid ? <Chip className="border-destructive/40 text-destructive">Invalid</Chip> :
    <Chip className="border-emerald-500/30 text-emerald-400">Valid</Chip>
  ) : <Chip className="border-emerald-500/30 text-emerald-400">Valid</Chip>;

  return (
    <div className="space-y-5">
      <div className="flex items-center gap-2 text-sm"><button type="button" onClick={onBack} className="text-muted-foreground underline underline-offset-2 hover:text-foreground">Capabilities list</button><ChevronRight className="h-3 w-3 text-muted-foreground" /></div>
      <Card className="p-5"><div className="flex flex-wrap items-start gap-4">
        <span className="flex h-12 w-11 shrink-0 items-center justify-center bg-accent text-[10px] font-bold text-accent-foreground" style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}>{capability.hiveLabel}</span>
        <div className="min-w-0 flex-1"><h3 className="text-lg font-semibold">{capability.displayName}</h3><p className="text-sm text-muted-foreground">{capability.summary}</p></div>
        <div className="flex items-center gap-2"><Chip>{capability.tier}</Chip><Chip>{capability.source}</Chip>{statusPill}</div>
      </div></Card>
      {capability.tier === "extension" && definitionStatus && (
        <DefinitionBanners status={definitionStatus} onOpenTab={() => onTabChange("definition")} onReset={onReset} />
      )}
      <div className="flex gap-6 border-b border-border">
        {tabs.map((tab) => <button key={tab.id} type="button" onClick={() => onTabChange(tab.id)} className={cn("pb-2.5 text-sm transition-colors border-b-2 -mb-px", activeTab === tab.id ? "border-accent text-foreground font-semibold" : "border-transparent text-muted-foreground hover:text-foreground")}>{tab.label}</button>)}
      </div>
      {children}
    </div>
  );
}
