import React, { useMemo } from "react";
import { cn } from "../../lib/utils";
import { getHiveHexBounds, HIVE_PREVIEW_FRAME, HIVE_HEX_SIZE } from "./hivePreviewLayout.js";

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

function Hex({ label, kind, className, badge, title, style, added, removed }) {
  const isSkill = kind === "skill";
  const isSlot = kind === "slot";
  const outerBg = added ? "bg-sky-400" : removed ? "bg-red-400" : isSkill ? "bg-accent" : isSlot ? "bg-muted-foreground/70" : "bg-white";
  const innerBg = isSkill || isSlot ? "bg-background text-muted-foreground" : "bg-accent text-accent-foreground";
  const innerColor = removed ? "text-red-400 line-through" : innerBg;
  return (
    <div className={cn("absolute focus-visible:outline-none", className)} title={title || label} style={style} tabIndex={0}>
      <div className={cn("absolute inset-0", outerBg)} style={{ clipPath: HEX_CLIP }} />
      <div
        className={cn(
          "absolute inset-[2px] flex items-center justify-center font-bold text-[9px]",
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
          added ? "bg-sky-400 text-accent-foreground" : "bg-red-400 text-white",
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

  const activeCapIds = useMemo(() => Object.keys(capabilities).filter((id) => id !== "toolbox"), [capabilities]);
  const baselineCapIds = useMemo(() => Object.keys(capabilitiesBaseline).filter((id) => id !== "toolbox"), [capabilitiesBaseline]);

  const addedCapIds = useMemo(() => activeCapIds.filter((id) => !baselineCapIds.includes(id)), [activeCapIds, baselineCapIds]);
  const removedCapIds = useMemo(() => baselineCapIds.filter((id) => !activeCapIds.includes(id)), [baselineCapIds, activeCapIds]);

  const activeSkillNames = useMemo(() => customSkills, [customSkills]);
  const addedSkillNames = useMemo(() => activeSkillNames.filter((n) => !skillsBaseline.includes(n)), [activeSkillNames, skillsBaseline]);
  const removedSkillNames = useMemo(() => skillsBaseline.filter((n) => !activeSkillNames.includes(n)), [skillsBaseline, activeSkillNames]);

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

  const nameDisplay = agentName || "Draft";
  const statusDisplay = editing ? "Running" : "Draft";

  const capCount = activeCapIds.length;
  const capLabel = capCount === 1 ? "1 capability" : `${capCount} capabilities`;
  const skillCount = activeSkillNames.length + activeCapIds.filter((id) => catalogById.get(id)?.skill).length;
  const skillLabel = skillCount === 1 ? "1 skill" : `${skillCount} skills`;
  const credsLabel = credentialsCount === 1 ? "1 attached" : `${credentialsCount} attached`;

  const hiveArea = (
    <div className="relative flex items-center justify-center" style={{ width: HIVE_PREVIEW_FRAME.width, height: HIVE_PREVIEW_FRAME.height }}>
      <div className="relative" style={{ width: HIVE_PREVIEW_FRAME.width, height: HIVE_PREVIEW_FRAME.height }}>
        {slots.map((pos, i) => {
          const item = hiveItems[i];
          const bounds = getHiveHexBounds(pos);
          return (
            <Hex
              key={item?.key || `slot-${i}`}
              label={item?.label || ""}
              kind={item?.kind || "slot"}
              title={item?.label}
              badge={editing ? (item?.added ? "+" : item?.removed ? "−" : undefined) : undefined}
              added={!!item?.added}
              removed={!!item?.removed}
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
            left: HIVE_PREVIEW_FRAME.width / 2 - HIVE_HEX_SIZE.width / 2,
            top: HIVE_PREVIEW_FRAME.height / 2 - HIVE_HEX_SIZE.height / 2,
            width: HIVE_HEX_SIZE.width,
            height: HIVE_HEX_SIZE.height,
            clipPath: HEX_CLIP,
            background: "hsl(var(--background))",
            boxShadow: "0 0 8px hsl(var(--accent) / .4)",
          }}
        >
          <div className="absolute inset-0 bg-white" style={{ clipPath: HEX_CLIP }} />
          <div className="absolute inset-[2px] flex flex-col items-center justify-center gap-0.5 bg-background" style={{ clipPath: HEX_CLIP }}>
            <span className="max-w-full text-[7px] font-bold text-foreground truncate px-1">{nameDisplay}</span>
            <span className="max-w-full text-[6px] text-muted-foreground uppercase tracking-wider px-1 truncate">{agentType || ""}</span>
            <span className="text-[6px] font-semibold text-muted-foreground">{statusDisplay}</span>
          </div>
        </div>
      </div>
    </div>
  );

  const summaryRows = (
    <div className="flex flex-col gap-1 text-xs text-muted-foreground">
      <div className="flex items-center justify-between">
        <span>{capLabel}</span>
        <span>{skillLabel}</span>
      </div>
      {podSecurity && (
        <div className="flex items-center justify-between border-t border-border pt-1">
          <span>Pod security</span>
          <span className={cn(
            "rounded-full px-2 py-0.5 text-[10px] font-medium",
            podSecurity.level === "restricted" ? "border border-emerald-500/50 text-emerald-500" : "border border-amber-500/50 text-amber-500",
          )}>
            {podSecurity.level}
          </span>
        </div>
      )}
      <div className="flex items-center justify-between border-t border-border pt-1">
        <span>Credentials</span>
        <span>{credsLabel}</span>
      </div>
    </div>
  );

  if (compact) {
    return (
      <div className="flex flex-col gap-2">
        {hiveArea}
        {summaryRows}
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-2">
      <p className="flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-wider text-accent">
        Live Hive preview
      </p>
      {hiveArea}
      {summaryRows}
    </div>
  );
}
