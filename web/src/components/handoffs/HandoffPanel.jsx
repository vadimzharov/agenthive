import React from "react";
import { MarkdownContent } from "../ui/MarkdownContent";

const STATE_TEXT = {
  pending: "Handoff pending while the task is queued or running.",
  submitted: "Handoff submitted.",
  missing: "No handoff: the agent finished without writing one",
  invalid: "Handoff is invalid.",
  disabled: "Handoff disabled for this task.",
};

export function handoffStateText(handoff) {
  const text = STATE_TEXT[handoff?.state] || "Handoff status unavailable.";
  return handoff?.state === "invalid" && handoff.reason ? `${text} ${handoff.reason}` : text;
}

export function HandoffBadge({ handoff }) {
  if (!handoff) return null;
  const outcome = handoff.outcome;
  return <span className="inline-flex rounded-full bg-muted px-2 py-0.5 text-[10px] font-medium text-muted-foreground" title={handoffStateText(handoff)}>{outcome || handoff.state}</span>;
}

export function HandoffPanel({ handoff, title = "Handoff" }) {
  if (!handoff) return null;
  const artifacts = Array.isArray(handoff.artifacts) ? handoff.artifacts : [];
  return (
    <section className="rounded-lg border border-border p-4 space-y-3" aria-label={title}>
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="text-sm font-semibold">{title}</h3>
        {handoff.outcome && <HandoffBadge handoff={handoff} />}
      </div>
      <p className="text-sm text-muted-foreground">{handoffStateText(handoff)}</p>
      {artifacts.length > 0 && <ul className="space-y-1 text-sm">{artifacts.map((artifact, index) => {
        const value = String(artifact);
        let safeURL = false;
        try { const parsed = new URL(value); safeURL = parsed.protocol === "http:" || parsed.protocol === "https:"; } catch {}
        return <li key={`${index}-${value}`} className="break-all">{safeURL ? <a className="text-accent hover:underline" href={value} target="_blank" rel="noopener noreferrer">{value}</a> : value}</li>;
      })}</ul>}
      {handoff.body && <MarkdownContent className="text-sm leading-relaxed" children={handoff.body} />}
    </section>
  );
}
