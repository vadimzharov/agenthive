import React, { useMemo } from "react";
import { cn } from "../../lib/utils";
import { getHiveHexBoundsIn, hiveLayoutFor } from "./hivePreviewLayout.js";
import { HintButton } from "./HintButton";
import { Pill } from "./DialogStepper";

const RING1_AXIAL = [
  { q: 1, r: -1 }, { q: 1, r: 0 }, { q: 0, r: 1 },
  { q: -1, r: 1 }, { q: -1, r: 0 }, { q: 0, r: -1 },
];
const RING2_AXIAL = [
  { q: 1, r: -2 }, { q: 2, r: -2 }, { q: 2, r: -1 }, { q: 2, r: 0 },
  { q: 1, r: 1 }, { q: 0, r: 2 }, { q: -1, r: 2 }, { q: -2, r: 2 },
  { q: -2, r: 1 }, { q: -2, r: 0 }, { q: -1, r: -1 }, { q: 0, r: -2 },
];
const HEX_CLIP = "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)";

function Hex({ label, kind, className, badge, title, style, added, removed, large, bad }) {
  const isSkill = kind === "skill";
  const isSlot = kind === "slot";
  const outerBg = bad ? "bg-red-500" : added ? "bg-sky-400" : removed ? "bg-red-400" : isSkill ? "bg-accent" : isSlot ? "bg-muted-foreground/70" : "bg-white";
  const innerBg = isSkill || isSlot ? "bg-background text-muted-foreground" : "bg-accent text-accent-foreground";
  const innerColor = removed ? "text-red-400 line-through" : innerBg;
  return (
    <div className={cn("absolute focus-visible:outline-none", className)} title={title || label} style={style} tabIndex={0}>
      <div className={cn("absolute inset-0", outerBg)} style={{ clipPath: HEX_CLIP }} />
      <div
        className={cn(
          "absolute inset-[2px] flex items-center justify-center font-bold",
          large ? "text-[12px]" : "text-[9px]",
          innerColor,
          removed ? "line-through" : "",
        )}
        style={{ clipPath: HEX_CLIP }}
      >
        {label}
      </div>
      {badge && (
        <span className={cn(
          "absolute top-1 right-1 flex h-3.5 w-3.5 items-center justify-center rounded-full text-[9px] font-bold z-10",
          added && !bad ? "bg-sky-400 text-accent-foreground" : "bg-red-500 text-white",
        )}>
          {badge}
        </span>
      )}
    </div>
  );
}

export function HivePreview({
  capabilities = {},
  catalog = [],
  customSkills = [],
  editing = false,
  pending = false,
  capabilitiesBaseline = {},
  skillsBaseline = [],
  podSecurity,
  agentName,
  agentType,
  mode,
  credentialsCount = 0,
  compact,
}) {
  const catalogById = useMemo(() => new Map(catalog.map((c) => [c.id, c])), [catalog]);

  const activeCapIds = useMemo(() => Object.keys(capabilities), [capabilities]);
  const baselineCapIds = useMemo(() => Object.keys(capabilitiesBaseline), [capabilitiesBaseline]);

  // Added/removed markers belong to edit mode only (mockup 11-edit-review).
  const addedCapIds = useMemo(() => (editing ? activeCapIds.filter((id) => !baselineCapIds.includes(id)) : []), [editing, activeCapIds, baselineCapIds]);
  const removedCapIds = useMemo(() => (editing ? baselineCapIds.filter((id) => !activeCapIds.includes(id)) : []), [editing, baselineCapIds, activeCapIds]);

  const activeSkillNames = useMemo(() => customSkills, [customSkills]);
  const addedSkillNames = useMemo(() => (editing ? activeSkillNames.filter((n) => !skillsBaseline.includes(n)) : []), [editing, activeSkillNames, skillsBaseline]);
  const removedSkillNames = useMemo(() => (editing ? skillsBaseline.filter((n) => !activeSkillNames.includes(n)) : []), [editing, skillsBaseline, activeSkillNames]);

  const hiveItems = useMemo(() => {
    const items = [];
    for (const id of activeCapIds) {
      const cap = catalogById.get(id);
      items.push({
        key: id,
        kind: "cap",
        label: cap?.hiveLabel || cap?.abbr || id.toUpperCase().slice(0, 4),
        added: addedCapIds.includes(id),
        removed: false,
        // Needs the Toolbox, which isn't added (mockup 12-toolbox-removed).
        bad: !!cap?.requires?.toolbox && !Object.hasOwn(capabilities, "toolbox"),
      });
    }
    for (const id of removedCapIds) {
      const cap = catalogById.get(id);
      items.push({
        key: "removed-" + id,
        kind: "cap",
        label: cap?.hiveLabel || cap?.abbr || id.toUpperCase().slice(0, 4),
        added: false,
        removed: true,
      });
    }
    for (const name of activeSkillNames) {
      const skill = catalogById.get(name);
      items.push({
        key: "skill-" + name,
        kind: "skill",
        label: skill?.hiveLabel || name.slice(0, 4).toUpperCase(),
        added: addedSkillNames.includes(name),
        removed: false,
      });
    }
    for (const name of removedSkillNames) {
      items.push({
        key: "skill-removed-" + name,
        kind: "skill",
        label: name.slice(0, 4).toUpperCase(),
        added: false,
        removed: true,
      });
    }
    return items;
  }, [activeCapIds, removedCapIds, activeSkillNames, removedSkillNames, addedCapIds, addedSkillNames, catalogById]);

  const slots = [...RING1_AXIAL, ...RING2_AXIAL.slice(0, Math.max(0, hiveItems.length - 6))];
  const layout = hiveLayoutFor(hiveItems.length);
  const large = layout.hex.width > 60;
  const frame = layout.frame;
  const hexSize = layout.hex;
  // The narrow strip shows the same hive scaled to about 130px wide.
  const stripScale = 130 / frame.width;

  const nameDisplay = agentName || "Draft";
  const statusDisplay = editing ? "Running" : "Draft";

  const capCount = activeCapIds.length;
  const capLabel = capCount === 1 ? "1 capability" : `${capCount} capabilities`;
  const skillCount = activeSkillNames.length + activeCapIds.filter((id) => catalogById.get(id)?.skill).length;
  const skillLabel = skillCount === 1 ? "1 skill" : `${skillCount} skills`;
  const credsLabel = credentialsCount === 1 ? "1 attached" : `${credentialsCount} attached`;

  const hiveArea = (
    <div className="relative flex flex-1 items-center justify-center">
      <div className="relative" style={{ width: frame.width, height: frame.height }}>
        {slots.map((pos, i) => {
          const item = hiveItems[i];
          const bounds = getHiveHexBoundsIn({ frame, hex: hexSize }, pos);
          return (
            <Hex
              key={item?.key || `slot-${i}`}
              label={item?.label || ""}
              kind={item?.kind || "slot"}
              title={item?.label}
              badge={item?.bad ? "!" : editing ? (item?.added ? "+" : item?.removed ? "−" : undefined) : undefined}
              bad={!!item?.bad}
              added={!!item?.added}
              removed={!!item?.removed}
              large={large}
              className={item?.removed ? "opacity-40" : ""}
              style={{
                left: bounds.left,
                top: bounds.top,
                width: bounds.width,
                height: bounds.height,
              }}
            />
          );
        })}
        <div
          className="absolute z-10 flex flex-col items-center justify-center gap-0.5"
          style={{
            left: frame.width / 2 - hexSize.width / 2,
            top: frame.height / 2 - hexSize.height / 2,
            width: hexSize.width,
            height: hexSize.height,
            clipPath: HEX_CLIP,
            background: "hsl(var(--background))",
            boxShadow: "0 0 8px hsl(var(--accent) / .4)",
          }}
        >
          <div className="absolute inset-0 bg-white" style={{ clipPath: HEX_CLIP }} />
          <div className="absolute inset-[2px] flex flex-col items-center justify-center gap-0.5 bg-background" style={{ clipPath: HEX_CLIP }}>
            <span className={cn("max-w-[80%] truncate font-bold text-foreground", large ? "text-[12px]" : "text-[7px]")}>{nameDisplay}</span>
            {large && <span className="rounded-[3px] border border-border px-1 text-[7px] font-semibold uppercase tracking-wider text-muted-foreground">{agentType || ""}{mode === "task" ? " · task" : ""}</span>}
            <span className={cn("flex items-center gap-1 font-semibold", large ? "text-[9px]" : "text-[6px]", editing ? "text-emerald-400" : "text-accent")}>
              <span className={cn("inline-block rounded-full", large ? "h-[5px] w-[5px]" : "h-[3px] w-[3px]", editing ? "bg-emerald-400" : "bg-accent")} />
              {statusDisplay}
            </span>
          </div>
        </div>
      </div>
    </div>
  );

  const psaPillClass = podSecurity?.level === "restricted"
    ? "border-emerald-500/50 text-emerald-400"
    : podSecurity?.level === "privileged"
      ? "border-red-500/60 text-red-400"
      : "border-accent/50 text-accent";
  const summaryRows = (
    <div className="text-xs text-muted-foreground">
      {!compact && (
        <div className="flex items-center gap-3 pb-2 pt-1.5 text-[11px]">
          <span className="flex items-center gap-1"><i className="inline-block h-3 w-[11px] bg-accent" style={{ clipPath: HEX_CLIP }} />capability</span>
          <span className="flex items-center gap-1"><i className="relative inline-block h-3 w-[11px] bg-accent" style={{ clipPath: HEX_CLIP }}><i className="absolute inset-[2px] bg-card" style={{ clipPath: HEX_CLIP }} /></i>skill</span>
          {editing && <span className="flex items-center gap-1"><i className="inline-block h-3 w-[11px] bg-sky-400" style={{ clipPath: HEX_CLIP }} />added</span>}
          {editing && <span className="flex items-center gap-1"><i className="inline-block h-3 w-[11px] bg-red-500" style={{ clipPath: HEX_CLIP }} />removed</span>}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border py-1"><span>{capLabel} · {skillLabel}</span></div>
      {podSecurity && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border py-1">
          <span className="inline-flex items-center gap-1.5 whitespace-nowrap">Pod security <HintButton tip="psa" /></span>
          <Pill className={psaPillClass}>{podSecurity.level}</Pill>
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border py-1">
        <span>Credentials</span>
        <span>{credsLabel}</span>
      </div>
    </div>
  );

  if (compact) {
    return (
      <div className="flex items-center gap-3">
        {/* A strip above the form on narrow screens (mockup 13): the hive scaled down. */}
        <div className="shrink-0" style={{ width: frame.width * stripScale, height: frame.height * stripScale }}>
          <div style={{ width: frame.width, height: frame.height, transform: `scale(${stripScale})`, transformOrigin: "top left" }}>{hiveArea}</div>
        </div>
        <div className="min-w-0 flex-1">{summaryRows}</div>
      </div>
    );
  }

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex items-center gap-2 px-4 pt-3.5">
        <b className="text-[11px] font-semibold uppercase tracking-[0.08em] text-muted-foreground">Live Hive preview</b>
        {pending && <Pill className="border-sky-500/50 text-sky-400">pending changes</Pill>}
      </div>
      {hiveArea}
      <div className="px-4 pb-3.5">{summaryRows}</div>
    </div>
  );
}
