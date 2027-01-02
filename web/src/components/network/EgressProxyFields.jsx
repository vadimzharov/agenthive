import React, { useEffect, useId, useState } from "react";
import { AlertTriangle } from "lucide-react";
import { cn } from "../../lib/utils";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Input } from "../ui/input";
import { EgressPresetRows } from "./EgressPresetRows.jsx";
import {
  effectivePresets, fixModelProblem, modelProblem, namesWithoutPreset, noProxyError, parseNoProxy, proxyModeLabel, syncNoProxyText,
} from "./egressProxyFields.js";

const CAPTION = "text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground";
const PILLS = { required: "border-orange-500/40 text-orange-400", default: "border-amber-500/40 text-amber-400", optional: "border-border text-muted-foreground" };

function Names({ names }) {
  return names.map((name, index) => <React.Fragment key={name}>{index > 0 && " "}<code className="rounded bg-muted px-1 py-0.5 text-[11px]">{name}</code></React.Fragment>);
}

function Warning({ children, action }) {
  return (
    <div role="status" className="flex flex-wrap items-start gap-2.5 rounded-md border border-orange-500/40 bg-orange-500/5 p-2.5 text-xs text-orange-300">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
      <p className="min-w-0 flex-1 basis-60 break-words">{children}</p>
      {action}
    </div>
  );
}

// How an agent connects: the egress proxy, the names that skip it, and the
// egress presets. Used by the agent's Network tab, the create and edit dialogs
// and templates. It makes no requests.
//
//   mode       fleet mode: off, optional, default or required
//   proxyOn    the effective value for this agent, not the stored one
//   noProxy    the agent's own names, a list
//   selected   the agent's own presets, a list of names
//   model      the server's answer about the agent's model, if there is one
//   noInternet true to warn that the agent would have no internet access
//   onChange   gets only what changed: { proxyOn }, { noProxy }, { presets },
//              or { presets, noProxy } for Add preset
export function EgressProxyFields({ mode = "off", proxyOn = false, noProxy = [], presets = [], selected = [], model, noInternet = false, showPresets = true, disabled = false, onChange }) {
  const id = useId();
  const required = mode === "required";
  const on = mode !== "off" && (required || proxyOn);
  const [text, setText] = useState(() => syncNoProxyText("", noProxy));
  useEffect(() => { setText((current) => syncNoProxyText(current, noProxy)); }, [noProxy]);

  const names = parseNoProxy(text);
  const error = on ? noProxyError(names) : "";
  const effective = effectivePresets({ presets, selected, mode });
  const fromPresets = [...new Set(effective.flatMap((preset) => preset.spec?.noProxy || preset.noProxy || []))];
  const unlisted = error ? [] : namesWithoutPreset(names, effective);
  const problem = on ? modelProblem(model, presets) : null;

  return (
    <div className="space-y-4">
      {mode !== "off" && (
        <div className="space-y-2">
          <div className={CAPTION}>Egress proxy</div>
          <label className={cn("flex items-start gap-3 rounded-[10px] border px-3 py-2.5", on ? "border-amber-500/40" : "border-border")}>
            <Checkbox className="mt-0.5 border-muted-foreground/60" checked={on} disabled={disabled || required} onCheckedChange={(value) => onChange?.({ proxyOn: value === true })} />
            <span className="min-w-0 flex-1">
              <span className="flex flex-wrap items-center gap-1.5">
                <span className="text-[13px] font-semibold">Use the egress proxy</span>
                <span className={cn("rounded border px-1.5 py-px text-[10px] font-semibold uppercase tracking-[0.05em]", PILLS[mode])}>{proxyModeLabel(mode)}</span>
              </span>
              <span className="mt-1 block text-xs text-muted-foreground">
                {required && "Required by your admin. "}Web traffic, Git and Docker builds go out through AgentHive’s proxy, which logs each host and refuses private addresses. The agent can still reach any public host.
              </span>
            </span>
          </label>
        </div>
      )}

      {problem && (
        <Warning action={(problem.preset || (problem.needsName && !problem.needsPreset)) && (
          <Button type="button" variant="secondary" size="sm" disabled={disabled} onClick={() => onChange?.(fixModelProblem(problem, { selected, noProxy: names }))}>{problem.preset ? "Add preset" : "Add name"}</Button>
        )}>
          <strong>This agent couldn’t reach its model.</strong> The proxy refuses <code>{problem.host}</code>
          {problem.needsPreset
            ? <>, because it’s a private address. {problem.preset ? `The preset “${problem.presetTitle}” opens it.` : "Add a preset that opens it."}</>
            : <>. Add the name to <strong>Skip the proxy for</strong>.</>}
        </Warning>
      )}

      {noInternet && <Warning><strong>This agent will have no internet access.</strong> Add a preset that opens it.</Warning>}

      {on && (
        <div className="space-y-2">
          <label htmlFor={`${id}-names`} className="block text-sm font-semibold">Skip the proxy for <small className="font-normal text-muted-foreground">(NO_PROXY, optional)</small></label>
          <Input id={`${id}-names`} value={text} disabled={disabled} className="font-mono text-xs" placeholder="git.corp.example, .internal.example" spellCheck={false} autoCapitalize="off"
            aria-describedby={`${id}-help`} aria-invalid={error ? true : undefined}
            onChange={(event) => { setText(event.target.value); onChange?.({ noProxy: parseNoProxy(event.target.value) }); }} />
          {error && <p role="alert" className="break-words text-xs text-orange-400">{error}</p>}
          <p id={`${id}-help`} className="text-xs text-muted-foreground">
            Names to connect to directly. Each one also needs a preset that opens it. Already skipped: this agent’s own services{fromPresets.length > 0 ? <>, the Kubernetes API, and <Names names={fromPresets} /> from its presets</> : " and the Kubernetes API"}.
          </p>
          {unlisted.length > 0 && <Warning>Check that a preset opens <Names names={unlisted} />. AgentHive can’t tell from a name, and without a preset the connection fails.</Warning>}
        </div>
      )}

      {showPresets && (
        <div className="space-y-2">
          <div className={CAPTION}>{on ? "Direct connections (egress presets)" : "Egress presets"}</div>
          {on && <p className="text-xs text-muted-foreground">These go around the proxy and aren’t logged. Use them for private addresses, and for traffic that isn’t web or Git, such as databases.</p>}
          <EgressPresetRows presets={presets} selected={selected} mode={mode} proxyOn={on} disabled={disabled} onChange={(next) => onChange?.({ presets: next })} />
        </div>
      )}
    </div>
  );
}
