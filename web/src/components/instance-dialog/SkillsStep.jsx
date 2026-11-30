import React from "react";
import { Plus, Lock, TriangleAlert } from "lucide-react";
import { Button } from "../ui/button";
import { HintButton } from "./HintButton";
import { Pill } from "./DialogStepper";
import { cn } from "../../lib/utils";

const HEX_CLIP = "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)";

// A skill's hex: built-in skills are grey (they belong to a capability),
// library skills on the Hive are outlined in the accent colour.
function SkillHex({ label, builtIn }) {
  return (
    <span className={cn("relative grid h-[39px] w-[34px] shrink-0 place-items-center", builtIn ? "bg-muted" : "bg-accent")} style={{ clipPath: HEX_CLIP }}>
      <span
        className={cn("absolute inset-[2px] grid place-items-center text-[9px] font-extrabold", builtIn ? "bg-muted text-muted-foreground" : "bg-background text-accent")}
        style={{ clipPath: HEX_CLIP }}
      >
        {label}
      </span>
    </span>
  );
}

// Skills that come with the added capabilities, from the catalog.
export function builtInSkills(capabilities, catalog) {
  return Object.keys(capabilities || {})
    .map((id) => catalog.find((c) => c.id === id))
    .filter((c) => c?.skill?.name)
    .map((c) => ({ name: c.skill.name, capability: c.displayName, capabilityId: c.id, label: c.hiveLabel || c.abbr || "MD" }));
}

// The Skills step (mockup 05-skills.png): one "Added" list with the
// skills capabilities bring (locked) and the library skills picked here.
export function SkillsStep({ builtIn = [], names = [], library = [], outdated = [], missing = [], onAdd, onView, onRemove, children }) {
  return (
    <div>
      <div className="mb-2.5 mt-1.5 flex items-center gap-2.5">
        <b className="text-xs font-semibold uppercase tracking-[0.06em] text-muted-foreground">Added · {builtIn.length + names.length}</b>
        <HintButton tip="skills" />
        <Button type="button" variant="secondary" size="sm" className="ml-auto" onClick={onAdd}>
          <Plus className="mr-1 h-3.5 w-3.5" /> Add skill
        </Button>
      </div>
      {children}
      {builtIn.length + names.length === 0 && (
        <p className="mb-3 rounded-[10px] border border-dashed border-border px-4 py-5 text-center text-[13px] text-muted-foreground">
          No skills yet. <b className="font-semibold text-foreground">Add skill</b> picks one from the library.
        </p>
      )}
      <div className="mb-4 flex flex-col gap-2">
        {builtIn.map((skill) => (
          <div key={"builtin-" + skill.name} className="flex items-center gap-2.5 rounded-[10px] border border-border bg-background px-2.5 py-2">
            <SkillHex label={skill.label} builtIn />
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-[13px] font-semibold">{skill.name}</span>
                <Pill>with {skill.capability}</Pill>
              </div>
              <p className="truncate text-[11.5px] text-muted-foreground">Comes and goes with the capability</p>
            </div>
            <div className="flex shrink-0 items-center gap-1">
              <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" onClick={() => onView({ name: skill.name, capability: skill.capability, capabilityId: skill.capabilityId, _builtIn: true })}>View</Button>
              <span className="flex items-center gap-1 text-[11.5px] text-muted-foreground"><Lock className="h-[11px] w-[11px]" /> automatic</span>
            </div>
          </div>
        ))}
        {names.filter((name) => !missing.includes(name)).map((name) => {
          const skill = library.find((s) => s.name === name);
          return (
            <div key={name} className="flex items-center gap-2.5 rounded-[10px] border border-border bg-background px-2.5 py-2">
              <SkillHex label={skill?.hive || "MD"} />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[13px] font-semibold">{name}</span>
                  {skill?.hive && <Pill className="border-accent/50 text-accent">on hive</Pill>}
                  {outdated.includes(name) && <Pill className="border-violet-500/60 text-violet-300">changed</Pill>}
                </div>
                <p className="truncate text-[11.5px] text-muted-foreground">{skill?.description || "(not in the library)"}</p>
              </div>
              <div className="flex shrink-0 items-center gap-1">
                <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" onClick={() => onView(skill || { name, description: "(not in library)" })}>View</Button>
                <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" onClick={() => onRemove(name)}>Remove</Button>
              </div>
            </div>
          );
        })}
        {missing.map((name) => (
          <div key={"missing-" + name} className="flex items-center gap-2.5 rounded-[10px] border border-red-500/60 bg-background px-2.5 py-2">
            <SkillHex label="MD" />
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-[13px] font-semibold">{name}</span>
              </div>
              <p className="flex items-center gap-1 text-[11.5px] text-red-400"><TriangleAlert className="h-3 w-3" /> This skill no longer exists in the library. Remove it to save.</p>
            </div>
            <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" onClick={() => onRemove(name)}>Remove</Button>
          </div>
        ))}
      </div>
      <p className="text-xs text-muted-foreground">Manage the library on Harness › Skills. On persistent agents, changes show Restart pending and apply when you restart the agent.</p>
    </div>
  );
}
