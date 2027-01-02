import React from "react";
import { AlertTriangle, Info } from "lucide-react";
import { Button } from "../ui/button";
import { Card } from "../ui/card";
import { PROXY_MODES, proxyCard, proxyReview } from "./egressProxyCard.js";

function Box({ warning, children }) {
  const Icon = warning ? AlertTriangle : Info;
  return (
    <div role={warning ? "status" : undefined} className={`mt-3 flex items-start gap-2.5 rounded-md border px-3 py-2.5 text-xs ${warning ? "border-orange-500/40 bg-orange-500/5 text-orange-300" : "border-sky-500/30 bg-sky-500/10 text-sky-300"}`}>
      <Icon className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
      <p className="min-w-0 break-words">{children}</p>
    </div>
  );
}

// The fleet mode of the egress proxy, as part of the page's one draft.
export function EgressProxyCard({ proxy, agents, saved, draft, disabled, onChange }) {
  const card = proxyCard({ proxy, agents, saved, draft });
  return (
    <Card className="overflow-hidden">
      <div className="border-b border-border px-5 py-4">
        <h3 className="text-sm font-semibold">Egress proxy</h3>
        <p className="mt-1 text-xs text-muted-foreground">One way out for web traffic and Git. Agents on the proxy can’t connect to the internet directly, with egress Open or Restricted.</p>
      </div>
      <div className="px-5 py-4 text-xs">
        {card.showModes && <>
          <div className="inline-flex flex-wrap rounded-md border border-border p-1" role="group" aria-label="Egress proxy mode">
            {PROXY_MODES.map(([mode, label]) => (
              <Button key={mode} type="button" size="sm" variant={draft === mode ? "default" : "ghost"} aria-pressed={draft === mode}
                disabled={disabled || (!card.installed && mode !== "off" && mode !== saved)} onClick={() => onChange(mode)}>{label}</Button>
            ))}
          </div>
          <p className="mt-3 text-muted-foreground">{card.modeText}</p>
        </>}
        {card.status && <p className="mt-4 text-muted-foreground"><span aria-hidden="true" className={`mr-2 inline-block h-2 w-2 rounded-full ${card.running ? "bg-emerald-500" : "bg-orange-400"}`} />{card.status}</p>}
        {card.problem && <Box warning><strong>{card.problem.title}</strong> {card.problem.text}</Box>}
        {card.waiting && <Box warning><strong>{card.waiting.title}</strong> {card.waiting.text}</Box>}
        {card.installed && card.limits && <Box>The proxy allows <strong>any public host</strong> and logs it. It refuses private addresses, but it doesn’t stop an agent from sending data out.</Box>}
        {!card.installed && <Box>The proxy isn’t installed. To install it, set <code className="rounded bg-muted px-1 py-0.5">egressProxy.enabled</code> in AgentHive’s Helm values. Installing it changes nothing for agents until you choose a mode here.</Box>}
      </div>
    </Card>
  );
}

// Part of the review before saving the network settings.
export function EgressProxyReview({ changes, presetNames }) {
  return proxyReview(changes, presetNames).map((item, index) => item.warning
    ? <Box key={index} warning><strong>{item.strong}</strong> {item.text}</Box>
    : <p key={index}><strong>{item.strong}</strong> {item.text}</p>);
}
