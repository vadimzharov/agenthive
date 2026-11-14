import React, { useEffect, useState } from "react";
import { cn } from "../lib/utils";
import { api } from "../lib/api";

// Same hex-grid tessellation as the fleet table, just drawn instead of
// listed: one hub hex per instance (name + phase) with its capability
// hexes sharing an edge with it -- the shared edge *is* the relationship,
// so there's nothing to connect with a line. Clusters are plain flex
// children (`flex-wrap`), so the map wraps onto however many rows the
// window needs instead of forcing one scrolling row.
//
// Issue #9 adds two things on top of that static layout:
//  - each cluster drifts gently on its own (`.hive-float`, see
//    index.css), and hovering one lifts/dims the rest, the same
//    hover-to-focus idea as Hindsight's memory graph, adapted to a
//    fixed tessellation instead of a force simulation.
//  - capability hexes are now positioned by hex-ring math instead of a
//    hand-placed 6-slot table, so a 7th+ capability (none exist yet --
//    capabilities.go's registry has exactly 6) spills into a second
//    ring instead of requiring a redesign. Only ring-2 hexes that are
//    actually on get drawn; nothing is pre-reserved, and the hex size
//    only shrinks once ring 2 is actually in use.
const HEX_W = 110;
const HEX_H = 127;
const HEX_W_SMALL = 68;
const HEX_H_SMALL = 78;
const CLUSTER_W = 368;
const CLUSTER_H = 354;
const CLUSTER_PAD = 16;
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

// Axial hex directions for ring 1, named so CAPABILITIES can keep
// pointing at a fixed slot name (NE/E/SE/SW/W/NW) -- this is what moved
// from a hand-placed pixel table (the old SLOT_POS) to a formula.
// axialToPixel(dir.q, dir.r, HEX_W, HEX_H) reproduces the old SLOT_POS
// values exactly; verified by hand before this replaced it.
const AXIAL_DIR = {
  E: { q: 1, r: 0 },
  NE: { q: 1, r: -1 },
  NW: { q: 0, r: -1 },
  W: { q: -1, r: 0 },
  SW: { q: -1, r: 1 },
  SE: { q: 0, r: 1 },
};

// The 12 ring-2 axial coordinates, walked in a fixed order so "the Nth
// capability past the first 6" always lands in the same visual slot on
// every cluster -- the same guarantee ring 1 already makes for its 6.
const RING2_AXIAL = [
  { q: -2, r: 2 }, { q: -1, r: 2 }, { q: 0, r: 2 }, { q: 1, r: 1 },
  { q: 2, r: 0 }, { q: 2, r: -1 }, { q: 2, r: -2 }, { q: 1, r: -2 },
  { q: 0, r: -2 }, { q: -1, r: -1 }, { q: -2, r: 0 }, { q: -2, r: 1 },
];

function axialToPixel(q, r, w, h) {
  return { x: w * (q + r / 2), y: 0.75 * h * r };
}

// A handful of desynced drift presets, cycled by cluster index -- so
// clusters don't all float in lockstep, without needing per-instance
// randomness that would reshuffle on every render.
const FLOAT_VARIANTS = [
  { dur: "7.6s", amp: "-9px", rot: "-1.1deg", delay: "0s" },
  { dur: "6.4s", amp: "-7px", rot: "1deg", delay: "-1.4s" },
  { dur: "8.2s", amp: "-10px", rot: "-0.8deg", delay: "-3.1s" },
  { dur: "7s", amp: "-8px", rot: "0.9deg", delay: "-2.2s" },
  { dur: "6.9s", amp: "-6px", rot: "-1deg", delay: "-4s" },
];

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
//
// Only the first 6 entries use `slot` (a ring-1 direction name) --
// a 7th+ entry has no fixed slot and instead gets the next free ring-2
// position, in registry order, among the capabilities that are "on".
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
// A bare "H S% L%" triple (not a full color) so index.css's pulsing
// `.hive-hub-glow` animation can reuse it as --glow for both the resting
// and animated drop-shadow.
const PHASE_GLOW_HUE = {
  Running: "160 70% 55%",
  Degraded: "38 92% 55%",
  Unknown: "0 84% 65%",
  Succeeded: "173 58% 50%",
  Failed: "0 84% 65%",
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

function toPos(q, r, w, h, cx, cy) {
  const { x, y } = axialToPixel(q, r, w, h);
  return { left: cx + x - w / 2, top: cy + y - h / 2 };
}

// Where every hex in a cluster goes, and how big the cluster box needs
// to be -- the ring-1-only case (<=6 capabilities on, today's only real
// case) is pixel-identical to the old hardcoded SLOT_POS/CLUSTER_W/H.
// Ring 2 only engages once a 7th+ capability is actually on, and only
// reserves space for the ring-2 hexes actually drawn, not the full ring.
function computeClusterLayout(spec) {
  const ring1 = CAPABILITIES.slice(0, 6).map((cap) => ({
    cap,
    state: capabilityState(spec, cap),
    axial: AXIAL_DIR[cap.slot],
  }));
  const ring2Source = CAPABILITIES.slice(6).filter((cap) => capabilityState(spec, cap) === "on");

  if (ring2Source.length === 0) {
    const w = HEX_W, h = HEX_H, cx = CLUSTER_W / 2, cy = CLUSTER_H / 2;
    return {
      w, h, small: false, clusterW: CLUSTER_W, clusterH: CLUSTER_H,
      hubPos: toPos(0, 0, w, h, cx, cy),
      ring1: ring1.map(({ cap, state, axial }) => ({ cap, state, pos: toPos(axial.q, axial.r, w, h, cx, cy) })),
      ring2: [],
    };
  }

  const w = HEX_W_SMALL, h = HEX_H_SMALL;
  const ring2 = ring2Source.map((cap, i) => ({ cap, axial: RING2_AXIAL[i] }));

  const axials = [{ q: 0, r: 0 }, ...ring1.map((r) => r.axial), ...ring2.map((r) => r.axial)];
  const pixels = axials.map(({ q, r }) => axialToPixel(q, r, w, h));
  const minX = Math.min(...pixels.map((p) => p.x)) - w / 2;
  const maxX = Math.max(...pixels.map((p) => p.x)) + w / 2;
  const minY = Math.min(...pixels.map((p) => p.y)) - h / 2;
  const maxY = Math.max(...pixels.map((p) => p.y)) + h / 2;
  const clusterW = Math.ceil(maxX - minX) + CLUSTER_PAD * 2;
  const clusterH = Math.ceil(maxY - minY) + CLUSTER_PAD * 2;
  const cx = -minX + CLUSTER_PAD;
  const cy = -minY + CLUSTER_PAD;

  return {
    w, h, small: true, clusterW, clusterH,
    hubPos: toPos(0, 0, w, h, cx, cy),
    ring1: ring1.map(({ cap, state, axial }) => ({ cap, state, pos: toPos(axial.q, axial.r, w, h, cx, cy) })),
    ring2: ring2.map(({ cap, axial }) => ({ cap, pos: toPos(axial.q, axial.r, w, h, cx, cy) })),
  };
}

function Hex({ left, top, w = HEX_W, h = HEX_H, className, style, tip, children }) {
  return (
    <div className="hex-slot absolute" style={{ left, top, width: w, height: h }} data-tip={tip}>
      <div className="absolute inset-0" style={{ clipPath: HEX_CLIP, background: "#fff" }} />
      <div
        className={cn("absolute flex items-center justify-center text-center", className)}
        style={{ inset: HEX_BORDER_W, clipPath: HEX_CLIP, ...style }}
      >
        {children}
      </div>
    </div>
  );
}

function CapabilityHex({ cap, state, abbr, pos, w, h, small }) {
  if (state === "on") {
    return (
      <Hex
        left={pos.left}
        top={pos.top}
        w={w}
        h={h}
        className={cn("bg-accent text-accent-foreground font-bold", small ? "text-[11px]" : "text-[13px]")}
        tip={`${cap.label}: on`}
      >
        {abbr}
      </Hex>
    );
  }
  // Not on -- either genuinely off for this instance, or (state === "na")
  // not associated with this agent type at all (e.g. TTY for a
  // non-opencode instance). Either way: a plain blank hex, not just an
  // unlabeled one -- no tooltip either, so it doesn't reveal which
  // capability slot it stands for. The ring-1 slot assignment is a fixed
  // layout detail, not something worth surfacing per empty hex, and it
  // only gets less meaningful as more capabilities are registered over
  // time. Filled to match the surrounding page exactly (not a
  // translucent color) so it reads as "empty" regardless of what's
  // behind it -- Hex's white border layer sits fully opaque right under
  // this fill, so an alpha-based fade here would wash out against that
  // white, not the page.
  return <Hex left={pos.left} top={pos.top} w={w} h={h} style={{ background: "hsl(var(--card))" }} />;
}

function HubHex({ instance, pos, w, h }) {
  const phase = instance.phase;
  const agentLabel = AGENT_TYPE_LABEL[instance.spec.agentType] || instance.spec.agentType;
  return (
    <Hex
      left={pos.left}
      top={pos.top}
      w={w}
      h={h}
      className="hive-hub-glow flex-col gap-1 bg-card text-foreground px-2"
      style={{ "--glow": PHASE_GLOW_HUE[phase] || "43 96% 56%" }}
      tip={`${instance.spec.name} — ${agentLabel} · ${instance.message || phase}`}
    >
      <span className="max-w-[92px] truncate text-sm font-bold leading-tight">{instance.spec.name}</span>
      <span className="rounded border border-border px-1.5 py-0.5 text-[9px] font-semibold uppercase tracking-wide text-muted-foreground">
        {agentLabel}
      </span>
      <span className={cn("text-[10px]", PHASE_DOT[phase] || "text-muted-foreground")}>● {phase}</span>
    </Hex>
  );
}

function AgentCluster({ instance, index, onSelect, labels, hovered, dimmed, onHoverChange, reducedMotion }) {
  const spec = instance.spec;
  const layout = computeClusterLayout(spec);
  const variant = FLOAT_VARIANTS[index % FLOAT_VARIANTS.length];

  return (
    <div
      className="relative shrink-0 cursor-pointer transition-[transform,opacity,filter] duration-300 ease-out"
      style={{
        width: layout.clusterW,
        height: layout.clusterH,
        opacity: dimmed ? 0.4 : 1,
        filter: dimmed ? "saturate(.5)" : "none",
        transform: hovered && !reducedMotion ? "translateY(-6px) scale(1.045)" : "none",
        zIndex: hovered ? 5 : 0,
      }}
      onMouseEnter={() => onHoverChange(index)}
      onMouseLeave={() => onHoverChange(null)}
      onClick={() => onSelect?.(instance)}
    >
      <div
        className="hive-float absolute inset-0"
        style={{ "--dur": variant.dur, "--amp": variant.amp, "--rot": variant.rot, "--delay": variant.delay }}
      >
        {layout.ring1.map(({ cap, state, pos }) => (
          <CapabilityHex
            key={cap.key}
            cap={cap}
            state={state}
            abbr={labels?.[cap.labelKey] ?? cap.abbr}
            pos={pos}
            w={layout.w}
            h={layout.h}
            small={layout.small}
          />
        ))}
        {layout.ring2.map(({ cap, pos }) => (
          <CapabilityHex
            key={cap.key}
            cap={cap}
            state="on"
            abbr={labels?.[cap.labelKey] ?? cap.abbr}
            pos={pos}
            w={layout.w}
            h={layout.h}
            small={layout.small}
          />
        ))}
        <HubHex instance={instance} pos={layout.hubPos} w={layout.w} h={layout.h} />
      </div>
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
  const [hoverIndex, setHoverIndex] = useState(null);
  const [reducedMotion] = useState(
    () => typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
  );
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
      {instances.map((inst, i) => (
        <AgentCluster
          key={inst.spec.name}
          instance={inst}
          index={i}
          onSelect={onSelect}
          labels={labels}
          hovered={hoverIndex === i}
          dimmed={hoverIndex !== null && hoverIndex !== i}
          onHoverChange={setHoverIndex}
          reducedMotion={reducedMotion}
        />
      ))}
    </div>
  );
}
