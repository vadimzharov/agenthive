import React from "react";
import { MarkdownContent } from "../ui/MarkdownContent";
import { handoffBadge, handoffStateText, isSafeArtifactURL } from "./handoffHelpers.js";

export { handoffStateText } from "./handoffHelpers.js";

export function HandoffBadge({ handoff }) {
  if (!handoff) return null;
  const badge = handoffBadge(handoff);
  return <span className={`inline-flex shrink-0 whitespace-nowrap rounded-full bg-muted px-2 py-0.5 text-[10px] font-medium ${badge.color}`} title={handoffStateText(handoff)}>{badge.label}</span>;
}

export function HandoffPanel({ handoff, title = "Handoff" }) {
  if (!handoff) return null;
  const artifacts = Array.isArray(handoff.artifacts) ? handoff.artifacts : [];
  return (
    <section className="rounded-lg border border-border p-4 space-y-3" aria-label={title}>
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-sm font-semibold">{title}</h3>
        <HandoffBadge handoff={handoff} />
      </div>
      {handoffStateText(handoff) && <p className="text-sm text-muted-foreground">{handoffStateText(handoff)}</p>}
      {artifacts.length > 0 && <div className="space-y-1">
        <h4 className="text-xs font-semibold text-muted-foreground">Artifacts</h4>
        <ul className="space-y-1 text-sm">{artifacts.map((artifact, index) => {
          const value = String(artifact);
          return <li key={`${index}-${value}`} className="break-all">{isSafeArtifactURL(value) ? <a className="text-accent hover:underline" href={value} target="_blank" rel="noopener noreferrer">{value}</a> : value}</li>;
        })}</ul>
      </div>}
      {handoff.body && <MarkdownContent className="text-sm leading-relaxed" children={handoff.body} />}
    </section>
  );
}
