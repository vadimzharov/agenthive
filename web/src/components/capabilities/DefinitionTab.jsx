import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { Card } from "../ui/card";

const SECTIONS = [
  ["basics", "Basics"],
  ["compatibility", "Compatibility"],
  ["settings", "Instance settings"],
  ["fleetSettings", "Fleet settings"],
  ["secrets", "Generated secrets"],
  ["chart", "Helm chart"],
  ["namespace", "Capability namespace"],
  ["agent", "Agent side"],
];

function JsonValue({ value }) {
  if (value === undefined || value === null || value === "") return <span className="text-muted-foreground">None</span>;
  if (typeof value === "boolean") return <span>{value ? "Yes" : "No"}</span>;
  if (typeof value === "string" || typeof value === "number") return <span className="break-words">{String(value)}</span>;
  return <pre className="overflow-x-auto whitespace-pre-wrap break-words rounded-md bg-muted/40 p-3 font-mono text-xs">{JSON.stringify(value, null, 2)}</pre>;
}

function Section({ title, children, open = false }) {
  return (
    <details open={open} className="rounded-md border border-border">
      <summary className="cursor-pointer px-4 py-3 text-sm font-semibold">{title}</summary>
      <div className="space-y-3 border-t border-border px-4 py-4">{children}</div>
    </details>
  );
}

function fieldRows(value) {
  if (!value || typeof value !== "object" || Array.isArray(value)) return [];
  return Object.entries(value);
}

export function DefinitionTab({ id }) {
  const [capability, setCapability] = useState(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    let current = true;
    setLoading(true);
    setError("");
    api.getCapability(id)
      .then((data) => { if (current) setCapability(data); })
      .catch((err) => { if (current) setError(err.message); })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [id]);

  if (loading) return <p className="py-5 text-sm text-muted-foreground">Loading definition…</p>;
  if (error) return <p className="text-sm text-destructive">Failed to load definition: {error}</p>;
  if (!capability) return null;

  const spec = capability.spec || {};
  const basics = {
    id: capability.id,
    displayName: spec.displayName ?? capability.displayName,
    shortName: spec.shortName,
    category: spec.category ?? capability.category,
    hiveLabel: spec.hiveLabel ?? capability.hiveLabel,
    summary: spec.summary ?? capability.summary,
    description: spec.description ?? capability.description,
    requires: spec.requires ?? capability.requires,
  };
  const sections = {
    basics,
    compatibility: spec.compatibility ?? capability.compatibility,
    settings: spec.settings ?? capability.settings,
    fleetSettings: spec.fleetSettings ?? capability.fleetSettings,
    secrets: spec.secrets,
    chart: spec.chart,
    namespace: spec.namespace,
    agent: spec.agent,
  };
  const hasCompleteSpec = Boolean(capability.spec);

  return (
    <div className="space-y-4">
      {!hasCompleteSpec && (
        <Card role="status" className="border-amber-500/40 bg-amber-500/10 p-4 text-sm text-amber-800 dark:text-amber-200">
          The capability detail API currently returns catalog fields, not the complete AgentCapability spec. Editing and saving are unavailable to avoid replacing definition fields that were not returned.
        </Card>
      )}
      <Card className="space-y-3 p-4">
        {SECTIONS.map(([key, title], index) => {
          const value = sections[key];
          const rows = fieldRows(value);
          return (
            <Section key={key} title={title} open={index === 0}>
              {rows.length ? rows.map(([name, fieldValue]) => (
                <div key={name} className="grid gap-1 sm:grid-cols-[minmax(8rem,0.3fr)_1fr] sm:items-start">
                  <span className="text-xs font-medium text-muted-foreground">{name}</span>
                  <JsonValue value={fieldValue} />
                </div>
              )) : <JsonValue value={value} />}
            </Section>
          );
        })}
      </Card>
    </div>
  );
}
