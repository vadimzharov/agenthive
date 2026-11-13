import React, { useEffect, useState } from "react";
import { cn } from "../lib/utils";
import { api } from "../lib/api";

// Same hex-grid tessellation as the fleet table, just drawn instead of
// listed: one hub hex per instance (name + phase) with its six capability
// hexes sharing an edge with it -- the shared edge *is* the relationship,
// so there's nothing to connect with a line. Clusters are plain flex
// children (`flex-wrap`), so the map wraps onto however many rows the
// window needs instead of forcing one scrolling row.
const HEX_W = 110;
const HEX_H = 127;
const CLUSTER_W = 368;
const CLUSTER_H = 354;
const HEX_CLIP = "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)";
// A plain CSS `border` on a clip-path shape renders as a rectangle and
// then gets clipped to the hex polygon along with everything else, so it
// only shows as stray slivers at the few points the rectangle's edges
// happen to touch the polygon -- not a hex-shaped outline. Hex instead
// draws two nested, independently clipped layers: a white outer hex
// (the border "color") and an inner hex inset by HEX_BORDER_W on every
// side (the actual fill), the standard way to fake a border on a
// clip-path shape.
const HEX_BORDER_W = 2;

// Position of each slot inside a CLUSTER_W x CLUSTER_H cluster box --
// computed so every hex is HEX_W x HEX_H and shares a full edge with its
// neighbors (true tessellation, not an approximation).
const SLOT_POS = {
  hub: { left: 129, top: 114 },
  NE: { left: 184, top: 18 },
  E: { left: 239, top: 114 },
  SE: { left: 184, top: 209 },
  SW: { left: 74, top: 209 },
  W: { left: 19, top: 114 },
  NW: { left: 74, top: 18 },
};

// Display label for each agentType value stored in StoredSpec.agentType --
// shown as a pill in the hub, under the instance name.
const AGENT_TYPE_LABEL = {
  opencode: "OpenCode",
  claude: "Claude",
  codex: "Codex",
};

// One entry per registered capability (see capabilities.go's
// capabilityRegistry) -- same slot for the same capability on every
// cluster, so the map stays learnable at a glance. `onlyFor` mirrors
// opencodeTerminalCapability.Validate: that slot can only ever be "on"
// for an opencode instance, never merely "off", on any other agent type.
// `labelKey` is the matching field in HarnessCapabilityLabels (see
// internal/instances/agent_settings.go) -- an admin override of `abbr`,
// fetched once below; `abbr` itself is just the fallback shown before
// that fetch resolves (or if it fails).
const CAPABILITIES = [
  { key: "buildkitEnabled", abbr: "BK", labelKey: "buildkitLabel", label: "buildkitd", slot: "NE" },
  { key: "registryEnabled", abbr: "REG", labelKey: "registryLabel", label: "registry", slot: "E" },
  { key: "k8sSandboxEnabled", abbr: "SBX", labelKey: "k8sSandboxLabel", label: "k8s-sandbox", slot: "SE" },
  {
    key: "k8sAwarenessEnabled",
    abbr: "K8S",
    labelKey: "k8sAwarenessLabel",
    label: "k8s-awareness",
    slot: "SW",
  },
  { key: "codeServerEnabled", abbr: "IDE", labelKey: "codeServerLabel", label: "code-server", slot: "W" },
  {
    key: "opencodeTerminalEnabled",
    abbr: "TTY",
    labelKey: "opencodeTerminalLabel",
    label: "opencodeTerminal",
    slot: "NW",
    onlyFor: "opencode",
  },
];

// Mirrors PhaseBadge's own phase->hue mapping (ui/badge.jsx) so the hub's
// glow/dot agree with the phase pill shown everywhere else in the app.
const PHASE_GLOW = {
  Running: "drop-shadow(0 0 10px rgba(16,185,129,0.55))",
  Degraded: "drop-shadow(0 0 10px rgba(245,158,11,0.5))",
  Unknown: "drop-shadow(0 0 10px rgba(248,113,113,0.5))",
  Succeeded: "drop-shadow(0 0 10px rgba(45,212,191,0.5))",
  Failed: "drop-shadow(0 0 10px rgba(248,113,113,0.5))",
};
const PHASE_DOT = {
  Running: "text-emerald-400",
  Provisioning: "text-sky-400",
  Degraded: "text-amber-400",
  Unknown: "text-red-400",
  Deleting: "text-zinc-400",
  Succeeded: "text-teal-400",
  Failed: "text-red-400",
};

function capabilityState(spec, cap) {
  if (cap.onlyFor && spec.agentType !== cap.onlyFor) return "na";
  return spec[cap.key] ? "on" : "off";
}

function Hex({ left, top, w = HEX_W, h = HEX_H, className, style, title, children }) {
  return (
    <div title={title} className="absolute" style={{ left, top, width: w, height: h, clipPath: HEX_CLIP, background: "#fff" }}>
      <div
        className={cn("absolute flex items-center justify-center text-center", className)}
        style={{ inset: HEX_BORDER_W, clipPath: HEX_CLIP, ...style }}
      >
        {children}
      </div>
    </div>
  );
}

function CapabilityHex({ cap, state, abbr }) {
  const pos = SLOT_POS[cap.slot];
  if (state === "on") {
    return (
      <Hex {...pos} className="bg-accent text-accent-foreground text-[13px] font-bold" title={cap.label}>
        {abbr}
      </Hex>
    );
  }
  // Not on -- either genuinely off for this instance, or (state === "na")
  // not associated with this agent type at all (e.g. TTY for a
  // non-opencode instance). Either way: an empty hex, not a labeled one,
  // so the map only labels what the instance actually has. Filled to
  // match the surrounding Card exactly (not a translucent color) so it
  // reads as "empty" regardless of what's behind it -- Hex's white
  // border layer sits fully opaque right under this fill, so an alpha-
  // based fade here would wash out against that white, not the page.
  return <Hex {...pos} style={{ background: "hsl(var(--card))" }} />;
}

function HubHex({ instance }) {
  const phase = instance.phase;
  const agentLabel = AGENT_TYPE_LABEL[instance.spec.agentType] || instance.spec.agentType;
  return (
    <Hex
      {...SLOT_POS.hub}
      className="flex-col gap-1 bg-card text-foreground px-2"
      style={{ filter: PHASE_GLOW[phase] || "none" }}
      title={instance.message || phase}
    >
      <span className="max-w-[92px] truncate text-sm font-bold leading-tight">{instance.spec.name}</span>
      <span className="rounded border border-border px-1.5 py-0.5 text-[9px] font-semibold uppercase tracking-wide text-muted-foreground">
        {agentLabel}
      </span>
      <span className={cn("text-[10px]", PHASE_DOT[phase] || "text-muted-foreground")}>● {phase}</span>
    </Hex>
  );
}

function AgentCluster({ instance, onSelect, labels }) {
  const spec = instance.spec;
  return (
    <div
      className="relative shrink-0 cursor-pointer"
      style={{ width: CLUSTER_W, height: CLUSTER_H }}
      onClick={() => onSelect?.(instance)}
    >
      {CAPABILITIES.map((cap) => (
        <CapabilityHex
          key={cap.key}
          cap={cap}
          state={capabilityState(spec, cap)}
          abbr={labels?.[cap.labelKey] ?? cap.abbr}
        />
      ))}
      <HubHex instance={instance} />
    </div>
  );
}

export function HiveMap({ instances, loading, error, onSelect }) {
  // Admin-overridable hex labels (Harness > Capabilities > "Hive map
  // labels") -- fetched once here rather than threaded in as a prop,
  // same reasoning each Harness tile fetches its own settings. Falls
  // back to each capability's own hardcoded `abbr` (via AgentCluster)
  // until this resolves, so there's no flash of unlabeled hexes.
  const [labels, setLabels] = useState(null);
  useEffect(() => {
    api.getHarnessCapabilityLabels().then(setLabels).catch(() => {});
  }, []);

  if (error) {
    return <p className="text-sm text-destructive px-4 py-6">Failed to load: {error}</p>;
  }
  if (loading) {
    return <p className="text-sm text-muted-foreground px-4 py-6">Loading…</p>;
  }
  if (instances.length === 0) {
    return <p className="text-sm text-muted-foreground px-4 py-6">No instances yet.</p>;
  }
  return (
    <div className="flex flex-wrap gap-x-8 gap-y-7 p-4">
      {instances.map((inst) => (
        <AgentCluster key={inst.spec.name} instance={inst} onSelect={onSelect} labels={labels} />
      ))}
    </div>
  );
}
