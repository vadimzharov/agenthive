import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Bot, ListChecks, Maximize2, Power, ZoomIn, ZoomOut } from "lucide-react";
import { cn } from "../lib/utils";
import { api } from "../lib/api";
import { RestartBadge } from "./RestartDialog";
import { HiveTaskChip } from "./HiveTaskChip";
import { UpdateBadge } from "./InstanceTable";
import { stepProgress, statusReason } from "./InstanceStatus";
import { taskCompactLine } from "../lib/taskTimes";
import { CAPABILITIES, isCapabilityOn } from "./hiveCapabilities";
import { MIN_ZOOM, MAX_ZOOM, DRAG_THRESHOLD, zoomDeltaFromWheel, exponentialZoom, zoomTowardCursor, clampPan } from "../lib/hiveZoomPan";

// Same hex-grid tessellation as the fleet table, just drawn instead of
// listed: one hub hex per instance (name + phase) with its capability
// hexes sharing an edge with it -- the shared edge *is* the relationship,
// so there's nothing to connect with a line.
//
// Issue #9 added two things on top of the original static layout:
//  - each cluster drifts gently on its own (`.hive-float`, see
//    index.css), and hovering one lifts/dims the rest, the same
//    hover-to-focus idea as Hindsight's memory graph, adapted to a
//    fixed tessellation instead of a force simulation.
//  - capability hexes are positioned by hex-ring math instead of a
//    hand-placed 6-slot table, so more than 6 capabilities can spill
//    into a second ring instead of requiring a redesign.
//
// Issue #18 dropped the fixed slot per capability that #9 still kept
// for ring 1: hexes are now generated from the capabilities actually on
// for the instance, in registry order, walked into HEX_WALK (ring 1
// clockwise from NE, then ring 2). Ring 1 is always drawn in full (any
// position not taken stays an empty hex); ring 2 only appears once more
// than 6 capabilities are on, and only its filled hexes are drawn. Hexes
// stay full size either way -- ring 2 just makes the cluster box bigger,
// and the scatter spaces clusters by the largest box actually on the map.
//
// Issue #11 replaced the `flex flex-wrap` container (page-width, but
// only one cluster tall, so a handful of instances just lined up in a
// single row) with a page-sized map: clusters are scattered across the
// full container via computeScatter below instead of flowing left to
// right, and scale down slightly as more instances join so the map
// stays legible without needing to scroll.
const HEX_W = 110;
const HEX_H = 127;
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

// Ring-1 axial positions, clockwise from NE (NE, E, SE, SW, W, NW) --
// the order enabled capabilities fill them in, so a 1-3 capability
// instance fills the right-hand side first.
const RING1_AXIAL = [
  { q: 1, r: -1 }, { q: 1, r: 0 }, { q: 0, r: 1 },
  { q: -1, r: 1 }, { q: -1, r: 0 }, { q: 0, r: -1 },
];

// The 12 ring-2 axial positions, continuing clockwise from where ring 1
// ends: (1, -2) is the hex straight above the hub, touching both NW (the
// last ring-1 hex filled) and NE (the first), so the first ring-2 hex
// always sits against occupied ring-1 hexes instead of off a corner.
const RING2_AXIAL = [
  { q: 1, r: -2 }, { q: 2, r: -2 }, { q: 2, r: -1 }, { q: 2, r: 0 },
  { q: 1, r: 1 }, { q: 0, r: 2 }, { q: -1, r: 2 }, { q: -2, r: 2 },
  { q: -2, r: 1 }, { q: -2, r: 0 }, { q: -1, r: -1 }, { q: 0, r: -2 },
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

// Half-diagonal of a ring-1-only cluster at scale 1 -- the minimum
// spacing estimate for the scatter below. HiveMap passes the largest
// half-diagonal actually on the map (a full-size ring-2 cluster is
// bigger than this), so neighbors are spaced for the biggest cluster.
const SCATTER_BASE_R = Math.hypot(CLUSTER_W, CLUSTER_H) / 2;

function hashStr(s) {
  let h = 0;
  for (let i = 0; i < s.length; i++) h = (Math.imul(31, h) + s.charCodeAt(i)) | 0;
  return h >>> 0;
}

// Deterministic PRNG (mulberry32) seeded from a plain integer -- so the
// same seed always produces the same sequence, unlike Math.random().
function mulberry32(seed) {
  return function () {
    seed |= 0;
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// Greedy farthest-candidate placement: for each cluster (in `names`
// order), sample a handful of candidate points and keep whichever is
// farthest from every cluster already placed, so clusters spread out
// across the map instead of overlapping or lining up in a grid or row.
// `names` must be sorted by the caller (not instance-array order, which
// can reshuffle between fetches) so the seed -- and so the resulting
// positions -- only change when the actual instance set or map size
// changes, never just because of a hover re-render or a reordered fetch.
// Density (`scale`) shrinks as more instances join, so the map keeps
// fitting everyone without needing to scroll.
function computeScatter(names, mapW, mapH, baseR = SCATTER_BASE_R) {
  const count = names.length;
  if (count === 0 || mapW <= 0 || mapH <= 0) return { positions: [], scale: 1 };

  const area = mapW * mapH;
  const idealR = Math.sqrt((area * 0.46) / (Math.PI * count));
  let scale = Math.min(1, Math.max(0.46, idealR / baseR));
  let r = baseR * scale + 20;
  const capR = Math.max(60, Math.min(mapW, mapH) / 2 - 10);
  if (r > capR) {
    scale *= capR / r;
    r = capR;
  }

  const rand = mulberry32(hashStr(`hive-scatter-${names.join("|")}-${mapW}x${mapH}-${Math.round(baseR)}`));
  const spanW = Math.max(mapW - 2 * r, 1);
  const spanH = Math.max(mapH - 2 * r, 1);
  const placed = [];
  for (let i = 0; i < count; i++) {
    let best = null;
    let bestScore = -Infinity;
    for (let c = 0; c < 48; c++) {
      const x = r + rand() * spanW;
      const y = r + rand() * spanH;
      if (placed.length === 0) {
        best = { x, y };
        break;
      }
      let minDist = Infinity;
      for (const p of placed) {
        const d = Math.hypot(x - p.x, y - p.y) - r * 2;
        if (d < minDist) minDist = d;
      }
      if (minDist > bestScore) {
        bestScore = minDist;
        best = { x, y };
      }
    }
    placed.push(best);
  }
  return { positions: placed, scale };
}

// Measures an element's content box live via ResizeObserver, so the
// scatter above can react to the map container actually resizing
// (sidebar collapse, window resize) rather than only running once.
// Returns a callback ref, not a ref object (issue #44): HiveMap first
// mounts in its loading/error/empty state without the measured div, so a
// mount-only effect found ref.current null, never ran again once the map
// rendered, and left the size at 0x0 (no clusters drawn). A callback ref
// runs whenever the element actually attaches or detaches.
function useElementSize() {
  const [size, setSize] = useState({ width: 0, height: 0 });
  const observer = useRef(null);
  const ref = useCallback((el) => {
    observer.current?.disconnect();
    observer.current = null;
    if (!el) return;
    const update = () => setSize({ width: el.clientWidth, height: el.clientHeight });
    update();
    observer.current = new ResizeObserver(update);
    observer.current.observe(el);
  }, []);
  useEffect(() => () => observer.current?.disconnect(), []);
  return [ref, size];
}

// Display label for each agentType value stored in StoredSpec.agentType --
// shown as a pill in the hub, under the instance name.
const AGENT_TYPE_LABEL = {
  opencode: "OpenCode",
  claude: "Claude",
  codex: "Codex",
};

// `labelKey` is the matching field in HarnessCapabilityLabels
// (see internal/instances/agent_settings.go) -- an admin override of
// `abbr`, fetched once below; `abbr` itself is just the fallback shown
// before that fetch resolves (or if it fails).
//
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
  Stopping: "38 92% 55%",
  Starting: "38 92% 55%",
};
const PHASE_DOT = {
  Running: "text-emerald-400",
  Provisioning: "text-sky-400",
  Updating: "text-indigo-400",
  Degraded: "text-amber-400",
  Unknown: "text-red-400",
  Deleting: "text-zinc-400",
  Succeeded: "text-teal-400",
  Failed: "text-red-400",
  Stopping: "text-amber-400",
  Stopped: "text-zinc-400",
  Starting: "text-amber-400",
};

// Ring 1 + ring 2. Past this the map doesn't grow a third ring: the last
// position becomes a "+N" hex instead (see computeClusterLayout).
const MAX_HARNESS_HEXES = RING1_AXIAL.length + RING2_AXIAL.length;

// Same purple as the "need update" badge in the Agents table and the
// Harness → Skills list, for a skill hex whose copy on this agent is
// outdated (instance.skillsOutdated).
const OUTDATED_COLOR = "#c084fc";

function toPos(q, r, w, h, cx, cy) {
  const { x, y } = axialToPixel(q, r, w, h);
  return { left: cx + x - w / 2, top: cy + y - h / 2 };
}

// Every harness element drawn around an agent's hub, in a fixed order so
// the layout is deterministic: the capabilities that are on (registry
// order), then the custom skills attached to the agent that opt into the
// Hive view (issue #121), in the agent's own spec.customSkills order.
// Neither kind has a reserved share of the positions. If there are more
// than MAX_HARNESS_HEXES, the first MAX_HARNESS_HEXES-1 keep their hexes
// and the last position becomes a "+N" item listing the rest.
function harnessItems(instance, skillsByName) {
  const items = CAPABILITIES.filter((cap) => isCapabilityOn(instance, cap)).map((cap) => ({
    kind: "capability",
    key: cap.key,
    cap,
  }));
  for (const name of instance.spec.customSkills || []) {
    const skill = skillsByName?.get(name);
    if (!skill?.showOnHive) continue;
    items.push({
      kind: "skill",
      key: `skill-${name}`,
      skill,
      outdated: !!instance.skillsOutdated?.includes(name),
    });
  }
  if (items.length <= MAX_HARNESS_HEXES) return items;
  const kept = items.slice(0, MAX_HARNESS_HEXES - 1);
  const rest = items.slice(MAX_HARNESS_HEXES - 1);
  return [...kept, { kind: "more", key: "more", rest }];
}

// Where every hex in a cluster goes, and how big the cluster box needs
// to be. The harness items (harnessItems above) fill RING1_AXIAL first,
// then RING2_AXIAL. Ring 1 is always drawn in full -- `item: null` marks
// an empty position -- while ring 2 only gets the hexes actually filled,
// so the box only grows for those. Hexes are always HEX_W/HEX_H; a
// ring-1-only box is the original CLUSTER_W/CLUSTER_H.
function computeClusterLayout(instance, skillsByName) {
  const items = harnessItems(instance, skillsByName);
  const ring1 = RING1_AXIAL.map((axial, i) => ({ item: items[i] || null, axial }));
  const ring2 = items.slice(RING1_AXIAL.length).map((item, i) => ({
    item,
    axial: RING2_AXIAL[i],
  }));

  const w = HEX_W, h = HEX_H;
  const axials = [{ q: 0, r: 0 }, ...ring1.map((c) => c.axial), ...ring2.map((c) => c.axial)];
  const pixels = axials.map(({ q, r }) => axialToPixel(q, r, w, h));
  const minX = Math.min(...pixels.map((p) => p.x)) - w / 2;
  const maxX = Math.max(...pixels.map((p) => p.x)) + w / 2;
  const minY = Math.min(...pixels.map((p) => p.y)) - h / 2;
  const maxY = Math.max(...pixels.map((p) => p.y)) + h / 2;
  // Never smaller than the original ring-1 box, and the hexes centered
  // in whatever extra room that leaves.
  const clusterW = Math.max(CLUSTER_W, Math.ceil(maxX - minX) + CLUSTER_PAD * 2);
  const clusterH = Math.max(CLUSTER_H, Math.ceil(maxY - minY) + CLUSTER_PAD * 2);
  const cx = (clusterW - (maxX - minX)) / 2 - minX;
  const cy = (clusterH - (maxY - minY)) / 2 - minY;

  const place = ({ item, axial }) => ({ item, pos: toPos(axial.q, axial.r, w, h, cx, cy) });
  return {
    w, h, clusterW, clusterH,
    hubPos: toPos(0, 0, w, h, cx, cy),
    ring1: ring1.map(place),
    ring2: ring2.map(place),
  };
}

function Hex({ left, top, w = HEX_W, h = HEX_H, className, style, tip, border = "#fff", borderW = HEX_BORDER_W, children }) {
  return (
    <div className="hex-slot absolute" style={{ left, top, width: w, height: h }} data-tip={tip}>
      <div className="absolute inset-0" style={{ clipPath: HEX_CLIP, background: border }} />
      <div
        className={cn("absolute flex items-center justify-center text-center", className)}
        style={{ inset: borderW, clipPath: HEX_CLIP, ...style }}
      >
        {children}
      </div>
    </div>
  );
}

function itemName(item, labels) {
  if (item.kind === "capability") return labels?.[item.cap.labelKey] ?? item.cap.abbr;
  return item.skill.hiveLabel;
}

// A custom skill opted into the Hive view (issue #121). Outlined -- card
// fill, accent border and text -- where a capability hex is solid accent:
// a capability is a deployed component, a skill is only instructions for
// the agent. The border turns purple when this agent's copy is outdated.
function SkillHex({ item, pos, w, h }) {
  const { skill, outdated } = item;
  const color = outdated ? OUTDATED_COLOR : "hsl(var(--accent))";
  const tip = `skill ${skill.name}: ${skill.description}${outdated ? " — outdated, save the agent to apply the new version" : ""}`;
  return (
    <Hex
      left={pos.left}
      top={pos.top}
      w={w}
      h={h}
      border={color}
      borderW={4}
      className="font-bold text-[13px]"
      style={{ background: "hsl(var(--card))", color }}
      tip={tip}
    >
      {skill.hiveLabel}
    </Hex>
  );
}

// The last position when there are more harness items than hexes: "+N",
// with every hidden item named in the tooltip.
function MoreHex({ item, pos, w, h }) {
  const names = item.rest.map((r) => (r.kind === "skill" ? `skill ${r.skill.name}` : r.cap.label));
  return (
    <Hex
      left={pos.left}
      top={pos.top}
      w={w}
      h={h}
      className="bg-card text-muted-foreground font-bold text-[15px]"
      tip={`${item.rest.length} more: ${names.join(", ")}`}
    >
      +{item.rest.length}
    </Hex>
  );
}

function HarnessHex({ item, labels, pos, w, h, instance }) {
  if (item?.kind === "skill") return <SkillHex item={item} pos={pos} w={w} h={h} />;
  if (item?.kind === "more") return <MoreHex item={item} pos={pos} w={w} h={h} />;
  return <CapabilityHex cap={item?.cap} abbr={item ? itemName(item, labels) : null} pos={pos} w={w} h={h} instance={instance} />;
}

function CapabilityHex({ cap, abbr, pos, w, h, instance }) {
  if (cap) {
    return (
      <Hex
        left={pos.left}
        top={pos.top}
        w={w}
        h={h}
        className="bg-accent text-accent-foreground font-bold text-[13px]"
        tip={cap.tip ? cap.tip(instance) : `${cap.label}: on`}
      >
        {abbr}
      </Hex>
    );
  }
  // An unfilled ring-1 position: a plain blank hex, no tooltip -- it
  // doesn't stand for any particular capability (positions are assigned
  // from whatever is on, not owned per capability). Filled to match the
  // surrounding page exactly (not a translucent color) so it reads as
  // "empty" regardless of what's behind it -- Hex's white border layer
  // sits fully opaque right under this fill, so an alpha-based fade here
  // would wash out against that white, not the page.
  return <Hex left={pos.left} top={pos.top} w={w} h={h} style={{ background: "hsl(var(--card))" }} />;
}

// The hub's tooltip: name, agent and phase, then (issue #42) the step in
// progress or why it's Degraded/Failed, on a second line.
// For tasks, includes timing info.
function hubTip(instance, agentLabel, tipMode) {
  const modeLabel = instance.spec.mode === "task" ? "One-shot task" : "Persistent agent";
  const head = `${instance.spec.name} — ${agentLabel} · ${modeLabel} · ${instance.phase}`;
  const progress = stepProgress(instance);
  const reason = statusReason(instance);
  let detail = reason?.text || "";
  if (progress?.step.state === "Running" && ["Provisioning", "Updating"].includes(instance.phase)) detail = `Step ${progress.index}/${progress.total}: ${detail || progress.step.name}`;
  if (instance.spec.mode === "task") {
    const compact = taskCompactLine(
      instance.taskStartedAt ? new Date(instance.taskStartedAt) : null,
      instance.taskCompletedAt ? new Date(instance.taskCompletedAt) : null,
      instance.phase
    );
    if (compact) detail = detail ? `${detail}; ${compact}` : compact;
  }
  if (detail.length > 90) detail = detail.slice(0, 89) + "…";
  return detail ? `${head}\n${detail}` : head;
}

function HubHex({ instance, pos, w, h, onRestart, onUpdate, onOpenAgentTab, onTagClick, parentName }) {
  const phase = instance.phase;
  const agentLabel = AGENT_TYPE_LABEL[instance.spec.agentType] || instance.spec.agentType;
  const isTask = instance.spec.mode === "task";
  const isStopped = phase === "Stopped";
  const tipMode = "";
  return (
    <Hex
      left={pos.left}
      top={pos.top}
      w={w}
      h={h}
      className="hive-hub-glow flex-col gap-1 bg-card text-foreground px-2"
      style={isStopped ? {} : { "--glow": PHASE_GLOW_HUE[phase] || "43 96% 56%" }}
      tip={hubTip(instance, agentLabel, tipMode)}
    >
      <span className="flex max-w-[92px] items-center gap-1 truncate text-sm font-bold leading-tight">
        {isTask ? <ListChecks className="h-3 w-3 shrink-0" /> : <Bot className="h-3 w-3 shrink-0" />}
        {instance.spec.name}
      </span>
      <span className="rounded border border-border px-1.5 py-0.5 text-[9px] font-semibold uppercase tracking-wide text-muted-foreground">
        {agentLabel}
      </span>
      {[...(instance.spec.tags || []).map((tag) => [tag, false]), ...(instance.systemTags || []).map((tag) => [tag, true])].length > 0 && <div className="flex max-w-[104px] flex-wrap justify-center gap-0.5">{[...(instance.spec.tags || []).map((tag) => [tag, false]), ...(instance.systemTags || []).map((tag) => [tag, true])].slice(0, 3).map(([tag, system]) => <button type="button" key={`${system}-${tag}`} onClick={(event) => { event.stopPropagation(); onTagClick?.(tag); }} className={`rounded-full border px-1 py-0.5 text-[8px] ${system ? "border-border text-muted-foreground" : "border-accent/40 text-accent"}`}>{tag}</button>)}</div>}
      {parentName && <span className="max-w-[92px] truncate text-[9px] text-muted-foreground">child of {parentName}</span>}
      {isTask && (
        <span className="flex items-center gap-1 rounded border border-border px-1.5 py-0.5 text-[9px] font-semibold uppercase tracking-wide text-muted-foreground">
          <ListChecks className="h-2.5 w-2.5" /> TASK
        </span>
      )}
      {isStopped ? (
        <span className="flex items-center gap-1 text-[10px] text-zinc-400">
          <Power className="h-2.5 w-2.5" /> Stopped
        </span>
      ) : (
        <span className={cn("text-[10px]", PHASE_DOT[phase] || "text-muted-foreground")}>● {phase}</span>
      )}
      {instance.spec.mode !== "task" && (
        <HiveTaskChip
          instance={instance}
          context={hubTip(instance, agentLabel, tipMode)}
          onOpenAgentTab={onOpenAgentTab}
        />
      )}
      <RestartBadge inst={instance} onRestart={onRestart} compact />
      <UpdateBadge updateAvailable={instance.updateAvailable} onUpdate={() => onUpdate?.(instance)} onRestart={onRestart} inst={instance} compact />
    </Hex>
  );
}

function AgentCluster({ instance, index, pos, scale, onSelect, onOpenAgentTab, onRestart, onUpdate, onTagClick, labels, skillsByName, hovered, dimmed, onHoverChange, reducedMotion, parentName }) {
  const layout = computeClusterLayout(instance, skillsByName);
  const variant = FLOAT_VARIANTS[index % FLOAT_VARIANTS.length];
  const lift = hovered && !reducedMotion ? -6 : 0;
  const hoverScale = hovered && !reducedMotion ? 1.045 : 1;
  const isFinishedTask = instance.spec.mode === "task" && (instance.phase === "Succeeded" || instance.phase === "Failed");
  const isStopped = instance.phase === "Stopped";
  const opacity = dimmed ? 0.4 : (hovered ? 1 : (isStopped ? 0.45 : (isFinishedTask ? 0.6 : 1)));
  const filter = dimmed ? "saturate(.5)" : (isStopped && !hovered ? "saturate(0)" : (isFinishedTask && !hovered ? "saturate(.4)" : "none"));

  return (
    <div
      className="absolute cursor-pointer transition-[transform,opacity,filter] duration-300 ease-out"
      style={{
        // left/top target this box's natural (unscaled) center at `pos`;
        // the scale transform below shrinks/grows it around that same
        // center (transform-origin defaults to 50% 50%), so the visual
        // center stays at `pos` regardless of `scale`.
        left: pos.x - layout.clusterW / 2,
        top: pos.y - layout.clusterH / 2,
        width: layout.clusterW,
        height: layout.clusterH,
        opacity: opacity,
        filter: filter,
        transform: `translateY(${lift}px) scale(${scale * hoverScale})`,
        zIndex: hovered ? 5 : 1,
      }}
      onMouseEnter={() => onHoverChange()}
      onMouseLeave={() => onHoverChange(null)}
      onClick={() => onSelect?.(instance)}
    >
      <div
        className="hive-float absolute inset-0"
        style={{ "--dur": variant.dur, "--amp": variant.amp, "--rot": variant.rot, "--delay": variant.delay }}
      >
        {[...layout.ring1, ...layout.ring2].map(({ item, pos }, i) => (
          <HarnessHex
            key={item ? item.key : `empty-${i}`}
            item={item}
            labels={labels}
            pos={pos}
            w={layout.w}
            h={layout.h}
            instance={instance}
          />
        ))}
        <HubHex instance={instance} pos={layout.hubPos} w={layout.w} h={layout.h} onRestart={onRestart} onUpdate={onUpdate} onOpenAgentTab={onOpenAgentTab} onTagClick={onTagClick} parentName={parentName} />
      </div>
    </div>
  );
}

export function HiveMap({ instances, loading, error, onSelect, onOpenAgentTab, onRestart, onUpdate, onTagClick }) {

  // Admin-overridable hex labels (Harness > Capabilities > "Hive map
  // labels") -- fetched once here rather than threaded in as a prop,
  // same reasoning each Harness tile fetches its own settings. Falls
  // back to each capability's own hardcoded `abbr` (via AgentCluster)
  // until this resolves, so there's no flash of unlabeled hexes.
  const [labels, setLabels] = useState(null);
  const [hoveredName, setHoveredName] = useState(null);
  const [reducedMotion] = useState(
    () => typeof window !== "undefined" && !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
  );
  const [mapRef, mapSize] = useElementSize();
  // Separate ref to access the DOM node in event handlers (mapRef is a callback ref).
  const mapNodeRef = useRef(null);
  const mapRefWithNode = useCallback((el) => {
    mapNodeRef.current = el;
    mapRef(el);
  }, [mapRef]);
  // Custom skills (issue #121): one list fetch for the whole map, not a
  // per-agent call. Only skills with showOnHive draw anything, so until
  // this resolves (or if it fails) the map just shows capabilities.
  const [skillsByName, setSkillsByName] = useState(null);
  useEffect(() => {
    api.getHarnessCapabilityLabels().then(setLabels).catch(() => {});
    api
      .listCustomSkills()
      .then((list) => setSkillsByName(new Map(list.map((sk) => [sk.name, sk]))))
      .catch(() => {});
  }, []);

  // Zoom and pan state (issue #450) — single state object, functional
  // updates, and a ref so the wheel listener doesn't need to re-register.
  const [view, setView] = useState({ zoom: 1, x: 0, y: 0 });
  const viewRef = useRef(view);
  viewRef.current = view;

  // Drag state refs (avoid re-renders during drag).
  const isDragging = useRef(false);
  const [dragging, setDragging] = useState(false);
  const dragStart = useRef(null);
  const panStart = useRef(null);
  const wasDrag = useRef(false);

  // Debounce will-change: drop it 150 ms after the last zoom change
  // to avoid re-rasterizing on every wheel event.
  const willChange = useRef(true);
  const willChangeTimer = useRef(null);

  const scheduleDropWillChange = useCallback(() => {
    if (willChangeTimer.current) clearTimeout(willChangeTimer.current);
    willChange.current = true;
    willChangeTimer.current = setTimeout(() => {
      willChange.current = false;
      // Force re-render to apply the style change.
      setView((v) => v);
    }, 150);
  }, []);

  // Wheel handler — registered once per mount, non-passive.
  useEffect(() => {
    const container = mapNodeRef.current;
    if (!container) return;

    const onWheel = (e) => {
      const r = zoomDeltaFromWheel(e, mapSize.height);
      if (!r.isZoom) return;

      e.preventDefault();
      const { zoom: currentZoom, x, y } = viewRef.current;
      const newZoom = clamp(exponentialZoom(currentZoom, r.delta), MIN_ZOOM, MAX_ZOOM);
      if (newZoom === currentZoom) return;

      const rect = container.getBoundingClientRect();
      const pan = zoomTowardCursor({
        currentZoom, newZoom, x, y,
        cursorX: e.clientX - rect.left,
        cursorY: e.clientY - rect.top,
        containerW: rect.width,
        containerH: rect.height,
      });
      setView({ zoom: newZoom, x: pan.x, y: pan.y });
      scheduleDropWillChange();
    };

    container.addEventListener("wheel", onWheel, { passive: false });
    return () => container.removeEventListener("wheel", onWheel);
  }, [mapSize.height, scheduleDropWillChange]);

  // Suppress click on the map container (capture phase) if it was a drag,
  // so the click never reaches a hex. Only suppress the single click that
  // ends the drag — reset wasDrag immediately so later clicks (e.g. zoom
  // buttons) are not swallowed.
  const suppressClick = useCallback((e) => {
    if (wasDrag.current) {
      wasDrag.current = false;
      e.stopPropagation();
      e.preventDefault();
    }
  }, []);

  // Pointer drag handlers — registered on window to track movement outside
  // the container, and on the container for pointerdown.
  useEffect(() => {
    const container = mapNodeRef.current;
    if (!container) return;

    const onPointerDown = (e) => {
      if (e.button !== 0) return;
      // Reset wasDrag on every pointerdown so a drag ending outside the
      // window still suppresses its click, and a subsequent pointerdown
      // doesn't leave the flag from a previous drag.
      wasDrag.current = false;
      // Ignore pointerdown on zoom buttons (they have data-hive-zoom-btn).
      if (e.target.closest("[data-hive-zoom-btn]")) return;
      isDragging.current = true;
      setDragging(true);
      dragStart.current = { clientX: e.clientX, clientY: e.clientY };
      panStart.current = { ...viewRef.current };
    };

    const onPointerMove = (e) => {
      if (!isDragging.current) return;
      const dx = e.clientX - dragStart.current.clientX;
      const dy = e.clientY - dragStart.current.clientY;
      if (Math.abs(dx) > DRAG_THRESHOLD || Math.abs(dy) > DRAG_THRESHOLD) {
        wasDrag.current = true;
      }
      const { x: px, y: py } = panStart.current;
      const { zoom } = viewRef.current;
      const contentW = mapSize.width;
      const contentH = mapSize.height;
      const newPan = clampPan({
        x: px + dx, y: py + dy, zoom,
        contentW, contentH,
        containerW: mapSize.width, containerH: mapSize.height,
      });
      setView((v) => ({ ...v, x: newPan.x, y: newPan.y }));
    };

    const onPointerUp = () => {
      isDragging.current = false;
      setDragging(false);
    };

    container.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("pointermove", onPointerMove);
    window.addEventListener("pointerup", onPointerUp);
    container.addEventListener("click", suppressClick, true);
    return () => {
      container.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("pointermove", onPointerMove);
      window.removeEventListener("pointerup", onPointerUp);
      container.removeEventListener("click", suppressClick, true);
    };
  }, [mapSize, suppressClick]);

  // Zoom button handler — zooms toward center of container.
  const zoomBy = useCallback((factor) => {
    setView((v) => {
      const newZoom = clamp(v.zoom * factor, MIN_ZOOM, MAX_ZOOM);
      if (newZoom === v.zoom) return v;
      const pan = zoomTowardCursor({
        currentZoom: v.zoom, newZoom, x: v.x, y: v.y,
        cursorX: mapSize.width / 2, cursorY: mapSize.height / 2,
        containerW: mapSize.width, containerH: mapSize.height,
      });
      scheduleDropWillChange();
      return { zoom: newZoom, x: pan.x, y: pan.y };
    });
  }, [mapSize, scheduleDropWillChange]);

  // Sorted so the scatter below is keyed by the instance *set*, not by
  // whatever order this particular fetch happened to return -- otherwise
  // two instances could swap scattered positions on a reorder alone.
  const sortedIds = useMemo(() => instances.map((inst) => inst.spec.id).slice().sort(), [instances]);
  // Space clusters for the biggest one actually on the map -- a ring-2
  // cluster is larger than the ring-1 default SCATTER_BASE_R assumes.
  const baseR = useMemo(
    () =>
      instances.reduce((m, inst) => {
        const { clusterW, clusterH } = computeClusterLayout(inst, skillsByName);
        return Math.max(m, Math.hypot(clusterW, clusterH) / 2);
      }, SCATTER_BASE_R),
    [instances, skillsByName]
  );
  const { posById, scale } = useMemo(() => {
    const { positions, scale: s } = computeScatter(sortedIds, mapSize.width, mapSize.height, baseR);
    const m = new Map();
    sortedIds.forEach((id, i) => m.set(id, positions[i]));
    return { posById: m, scale: s };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sortedIds.join("|"), mapSize.width, mapSize.height, baseR]);
  const instancesById = useMemo(() => new Map(instances.map((inst) => [inst.spec.id, inst])), [instances]);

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
    <div
      ref={mapRefWithNode}
      className="relative h-full min-h-[560px] overflow-hidden select-none"
      style={{ cursor: dragging ? "grabbing" : "grab" }}
    >
      <div
        className="absolute inset-0"
        style={{
          transform: `translate(${view.x}px, ${view.y}px) scale(${view.zoom})`,
          transformOrigin: "0 0",
          willChange: willChange.current ? "transform" : "auto",
        }}
      >
        <svg className="pointer-events-none absolute inset-0 h-full w-full overflow-visible" aria-hidden="true">
          {instances.map((inst) => {
            // A position can be missing (the scatter can return fewer
            // positions than ids), like the cluster render below guards.
            const parent = inst.spec.parentId ? posById.get(inst.spec.parentId) : null;
            const child = posById.get(inst.spec.id);
            if (!parent || !child) return null;
            return <line key={`line-${inst.spec.id}`} x1={parent.x} y1={parent.y} x2={child.x} y2={child.y} stroke="hsl(var(--accent))" strokeOpacity=".45" strokeWidth="2" strokeDasharray="5 5" />;
          })}
        </svg>
        {instances.map((inst, i) => {
          const pos = posById.get(inst.spec.id);
          if (!pos) return null;
          return (
            <AgentCluster
              key={inst.spec.id}
              instance={inst}
              index={i}
              pos={pos}
              scale={scale}
              onSelect={onSelect}
              onOpenAgentTab={onOpenAgentTab}
              onRestart={onRestart}
              onUpdate={onUpdate}
              onTagClick={onTagClick}
              labels={labels}
              skillsByName={skillsByName}
              hovered={hoveredName === inst.spec.id}
              dimmed={hoveredName !== null && hoveredName !== inst.spec.id}
              onHoverChange={(h) => setHoveredName(h === null ? null : inst.spec.id)}
              reducedMotion={reducedMotion}
              parentName={instancesById.get(inst.spec.parentId)?.spec.name}
            />
          );
        })}
      </div>
      {/* Zoom controls — outside the transform layer so they don't move */}
      <div className="absolute bottom-4 right-4 z-10 flex flex-col gap-1">
        <button
          type="button"
          className="hive-zoom-btn"
          data-hive-zoom-btn
          aria-label="Zoom in"
          title="Zoom in"
          onClick={() => zoomBy(1.25)}
        >
          <ZoomIn className="h-4 w-4" />
        </button>
        <button
          type="button"
          className="hive-zoom-btn"
          data-hive-zoom-btn
          aria-label="Zoom out"
          title="Zoom out"
          onClick={() => zoomBy(0.8)}
        >
          <ZoomOut className="h-4 w-4" />
        </button>
        <button
          type="button"
          className="hive-zoom-btn"
          data-hive-zoom-btn
          aria-label="Fit to view"
          title="Fit to view"
          onClick={() => setView({ zoom: 1, x: 0, y: 0 })}
        >
          <Maximize2 className="h-4 w-4" />
        </button>
      </div>
    </div>
  );
}

function clamp(v, min, max) {
  return Math.max(min, Math.min(max, v));
}
