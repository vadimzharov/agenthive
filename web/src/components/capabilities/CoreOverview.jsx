import React from "react";
import { Card } from "../ui/card";
import { cn } from "../../lib/utils";
import { MarkdownContent } from "../ui/MarkdownContent";

function Chip({ children, className = "" }) {
  return <span className={`inline-flex rounded-full border border-border px-2 py-0.5 text-[10px] font-medium capitalize text-muted-foreground ${className}`}>{children}</span>;
}

function AgentTypePill({ type }) {
  const label = { opencode: "OpenCode", claude: "Claude", codex: "Codex" }[type] || type;
  return <Chip>{label}</Chip>;
}

export function CoreOverview({ capability, instances = [], agentCount }) {
  const compat = capability.compatibility || {};
  const requires = capability.requires || {};
  const adds = capability.adds || {};
  return (
    <div className="grid gap-5 lg:grid-cols-2">
      <div className="space-y-5">
        <Card className="p-5">
          <h4 className="mb-3 text-sm font-semibold">About</h4>
          {capability.description ? <MarkdownContent className="text-sm leading-relaxed text-muted-foreground">{capability.description}</MarkdownContent> : <p className="text-sm italic text-muted-foreground">No extended description.</p>}
        </Card>
        {capability.settings && capability.settings.length > 0 && (
          <Card className="p-5">
            <h4 className="mb-3 text-sm font-semibold">What owners set</h4>
            <p className="mb-3 text-xs text-muted-foreground">These settings are configured per-instance when creating or editing an agent.</p>
            <ul className="space-y-2 text-sm text-muted-foreground">
              {capability.settings.map((setting) => <li key={setting.key} className="flex items-baseline gap-2"><span className="w-24 shrink-0 font-mono text-xs">{setting.key}</span><span>{setting.label || setting.type}</span>{setting.password ? <Chip>Secret</Chip> : null}</li>)}
            </ul>
          </Card>
        )}
      </div>
      <div className="space-y-5">
        <Card className="p-5">
          <h4 className="mb-3 text-sm font-semibold">Facts</h4>
          <dl className="space-y-2 text-sm">
            <Fact label="ID" value={capability.id} />
            <Fact label="Category" value={capability.category} />
            <Fact label="Tier" value={capability.tier} />
            <Fact label="Source" value={capability.source} />
            <Fact label="Hive label" value={capability.hiveLabel} />
            {compat.agentTypes && <Fact label="Agent types" value={compat.agentTypes.length === 1 && compat.agentTypes[0] === "*" ? "All" : compat.agentTypes.map(AgentTypePill).length ? compat.agentTypes.map(AgentTypePill) : compat.agentTypes.join(", ") } />}
            {compat.modes && <Fact label="Modes" value={compat.modes.join(", ")} />}
            {compat.builtInFor && compat.builtInFor.length > 0 && <Fact label="Built-in for" value={compat.builtInFor.map(AgentTypePill).length ? compat.builtInFor.map(AgentTypePill) : compat.builtInFor.join(", ") } />}
            {requires.toolbox && <Fact label="Requires" value="Toolbox" />}
            {requires.adminOnly && <Fact label="Requires" value="Admin role" />}
            {adds.sidecars && adds.sidecars.length > 0 && <Fact label="Sidecars" value={adds.sidecars.join(", ")} />}
            {adds.namespaces && adds.namespaces.length > 0 && <Fact label="Namespaces" value={adds.namespaces.join(", ")} />}
            {adds.podSecurity && <Fact label="Pod security" value={adds.podSecurity} />}
            {adds.surfaces && adds.surfaces.length > 0 && <Fact label="Surfaces" value={adds.surfaces.join(", ")} />}
            {capability.skill && <Fact label="Skill" value={<Chip>Has skill</Chip>} />}
            <Fact label="Used by" value={`${agentCount} agent${agentCount !== 1 ? "s" : ""}`} />
          </dl>
        </Card>
      </div>
    </div>
  );
}

function Fact({ label, value }) {
  return <div className="flex items-baseline gap-2"><dt className="w-28 shrink-0 text-muted-foreground">{label}</dt><dd className="font-medium">{value}</dd></div>;
}
