import React from "react";
import { AlertTriangle } from "lucide-react";
import { opensInternetDirectly, presetName, presetTitle } from "../network/egressProxyFields.js";
import { Button } from "../ui/button";
import { pendingSwitch, proxyRoutes, skippedNames } from "./agentAccess.js";

// Shown while the running agent doesn't match its proxy setting yet.
export function ProxyPendingBanner({ proxy, spec, onRestart }) {
  const pending = pendingSwitch(proxy, spec);
  if (!pending) return null;
  return (
    <div role="status" className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-orange-500/40 bg-orange-500/5 px-4 py-3 text-sm">
      <AlertTriangle className="h-4 w-4 shrink-0 text-orange-400" aria-hidden="true" />
      <p className="min-w-0 flex-1 basis-60"><strong>{pending.title}</strong> {pending.text}</p>
      {onRestart && !spec.stopped && <Button type="button" size="sm" variant="secondary" onClick={onRestart}>Restart agent</Button>}
    </div>
  );
}

function Row({ label, children }) {
  return (
    <div className="grid gap-x-4 gap-y-0.5 border-t border-border py-2.5 sm:grid-cols-[190px_1fr]">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  );
}

// What goes through the egress proxy for the running agent, and what doesn't.
export function AgentProxySection({ network, presets, capabilities }) {
  const proxy = network.egressProxy;
  if (!proxy?.applied) return null;
  const routes = proxyRoutes(capabilities);
  const titles = Object.fromEntries(presets.map((preset) => [presetName(preset), presetTitle(preset)]));
  const direct = new Set(presets.filter(opensInternetDirectly).map(presetName));
  const applied = (network.effectivePresets || []).filter((preset) => proxy.mode !== "required" || !direct.has(preset.name));
  return (
    <section className="rounded-lg border border-border bg-card p-4 text-xs sm:p-5" aria-label="Egress proxy">
      <h3 className="mb-3 flex items-center gap-2 text-sm font-semibold">Egress proxy
        {proxy.running === false
          ? <span className="rounded border border-orange-500/50 px-1.5 py-0.5 text-[10.5px] uppercase tracking-wider text-orange-400">Not running</span>
          : <span className="rounded border border-emerald-500/50 px-1.5 py-0.5 text-[10.5px] uppercase tracking-wider text-emerald-400">On</span>}
      </h3>
      <dl>
        <Row label="Through the proxy">{routes.proxied}</Row>
        {routes.app && <Row label="Depends on the app">{routes.app}</Row>}
        <Row label="Direct, internal">{routes.internal}</Row>
        <Row label="Direct, by preset">
          {applied.length === 0 ? "None" : applied.map((preset, index) => (
            <React.Fragment key={preset.name}>
              {index > 0 && ", "}{preset.displayName || titles[preset.name] || preset.name}
              {direct.has(preset.name) && <span className="ml-1.5 whitespace-nowrap rounded border border-orange-500/40 px-1.5 py-px text-[10px] font-semibold uppercase tracking-[0.05em] text-orange-400">Around the proxy</span>}
            </React.Fragment>
          ))}
        </Row>
        <Row label={<>Skips the proxy for <span className="whitespace-nowrap">(NO_PROXY)</span></>}>
          {skippedNames(proxy.noProxy, titles).map(({ from, names }) => (
            <span key={from} className="mb-1.5 block last:mb-0">
              <span className="text-muted-foreground">{from}:</span>{" "}
              {names.map((name) => <React.Fragment key={name}><code className="inline-block max-w-full break-all rounded bg-muted px-1 py-0.5 text-[11px]">{name}</code>{" "}</React.Fragment>)}
            </span>
          ))}
        </Row>
      </dl>
    </section>
  );
}
