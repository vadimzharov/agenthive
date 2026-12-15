import React from "react";
import { ResourceCheckboxPicker } from "./ResourceCheckboxPicker";

export function EnvSecretPicker({ open, onOpenChange, credentials = [], selectedIds = [], onToggle }) {
  return <ResourceCheckboxPicker
    open={open}
    onOpenChange={onOpenChange}
    title="Add environment secrets"
    items={credentials}
    selectedIds={selectedIds}
    onToggle={onToggle}
    getSearchText={(credential) => `${credential.name} ${(credential.envKeys || []).join(" ")} ${credential.description || ""}`}
    searchPlaceholder="Search by name or variable…"
  />;
}

export function SkillPicker({ open, onOpenChange, skills = [], selectedNames = [], onToggle }) {
  const selectedIds = skills.filter((skill) => selectedNames.includes(skill.name)).map((skill) => skill.name);
  return <ResourceCheckboxPicker
    open={open}
    onOpenChange={onOpenChange}
    title="Add skills"
    items={skills}
    selectedIds={selectedIds}
    onToggle={onToggle}
    getId={(skill) => skill.name}
    getName={(skill) => skill.name}
    getCategory={(skill) => skill.hive ? "On Hive" : ""}
    getSearchText={(skill) => `${skill.name} ${skill.description || ""} ${skill.owner || ""}`}
    categories={["All", "Mine", "Shared", "On Hive"]}
    searchPlaceholder="Search skills…"
    renderDetails={(skill) => <p className="mt-0.5 text-xs text-muted-foreground">{skill.description}</p>}
  />;
}
