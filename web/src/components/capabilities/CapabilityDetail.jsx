import React from "react";
import { ChevronRight } from "lucide-react";
import { Card } from "../ui/card";
import { cn } from "../../lib/utils";
import { DefinitionBanners } from "./DefinitionBanners";
import { statusPillInfo } from "./statusPill.js";

function Chip({ children, className = "" }) {
  return <span className={`inline-flex rounded-full border border-border px-2 py-0.5 text-[10px] font-medium capitalize text-muted-foreground ${className}`}>{children}</span>;
}

export function CapabilityDetail({ capability, instances = [], onBack, activeTab, onTabChange, children, definition, onReset }) {
  if (!capability) return <p className="py-5 text-sm text-muted-foreground">Loading…</p>;
  const tabs = [
    { id: "overview", label: "Overview" },
    { id: "fleet-settings", label: "Fleet settings" },
    ...(capability.tier === "extension" ? [{ id: "definition", label: "Definition" }] : []),
    ...(capability.skill ? [{ id: "skill", label: "Skill" }] : []),
    { id: "agents", label: "Agents" },
  ];
  // Same priority as the catalog list (Invalid > Newer built-in > Edited >
  // Valid); "Not in use" is a list-only pill, so inUse is passed as true.
  const pill = statusPillInfo(definition?.status, true, 1);
  const statusPill = <Chip className={pill.className}>{pill.label}</Chip>;

  return (
    <div className="space-y-5">
      <div className="flex items-center gap-2 text-sm"><button type="button" onClick={onBack} className="text-muted-foreground underline underline-offset-2 hover:text-foreground">Capabilities list</button><ChevronRight className="h-3 w-3 text-muted-foreground" /></div>
      <Card className="p-5"><div className="flex flex-wrap items-start gap-4">
        <span className="flex h-12 w-11 shrink-0 items-center justify-center bg-accent text-[10px] font-bold text-accent-foreground" style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}>{capability.hiveLabel}</span>
        <div className="min-w-0 flex-1"><h3 className="text-lg font-semibold">{capability.displayName}</h3><p className="text-sm text-muted-foreground">{capability.summary}</p></div>
        <div className="flex items-center gap-2"><Chip>{capability.tier}</Chip><Chip>{capability.source}</Chip>{statusPill}</div>
      </div></Card>
      {capability.tier === "extension" && definition?.status && (
        <DefinitionBanners status={definition.status} spec={definition.spec} builtIn={definition.builtIn} onOpenTab={() => onTabChange("definition")} onReset={onReset} />
      )}
      <div className="flex gap-6 border-b border-border">
        {tabs.map((tab) => <button key={tab.id} type="button" onClick={() => onTabChange(tab.id)} className={cn("pb-2.5 text-sm transition-colors border-b-2 -mb-px", activeTab === tab.id ? "border-accent text-foreground font-semibold" : "border-transparent text-muted-foreground hover:text-foreground")}>{tab.label}</button>)}
      </div>
      {children}
    </div>
  );
}
