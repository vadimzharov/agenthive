export const RING1_AXIAL = [
  { q: 1, r: -1 }, { q: 1, r: 0 }, { q: 0, r: 1 },
  { q: -1, r: 1 }, { q: -1, r: 0 }, { q: 0, r: -1 },
];
export const RING2_AXIAL = [
  { q: 1, r: -2 }, { q: 2, r: -2 }, { q: 2, r: -1 }, { q: 2, r: 0 },
  { q: 1, r: 1 }, { q: 0, r: 2 }, { q: -1, r: 2 }, { q: -2, r: 2 },
  { q: -2, r: 1 }, { q: -2, r: 0 }, { q: -1, r: -1 }, { q: 0, r: -2 },
];
export const MAX_HARNESS_HEXES = RING1_AXIAL.length + RING2_AXIAL.length;

// Build the one ordered representation used by the saved Hive map and the
// editor preview. Catalog order is authoritative for capabilities; skills
// follow the agent's customSkills order.
export function harnessHexItems({
  capabilities = {}, baselineCapabilities = {}, customSkills = [], baselineSkills = [],
  editing = false, definition, catalog = [], skillsByName,
}) {
  const active = new Set(Object.keys(capabilities || {}));
  const baseline = new Set(Object.keys(baselineCapabilities || {}));
  const rows = [];
  for (const cap of catalog) {
    const id = cap.id;
    const intrinsicTerminal = id === "terminal" && !!definition?.interactive?.terminal;
    const on = active.has(id) || intrinsicTerminal;
    const removed = editing && !on && baseline.has(id);
    if (!on && !removed) continue;
    rows.push({ kind: "capability", key: id, id, capability: cap, label: cap.hiveLabel || id,
      added: editing && on && !baseline.has(id) && !intrinsicTerminal, removed,
      bad: !!cap.requires?.toolbox && on && !active.has("toolbox"),
      tip: cap.displayName || id });
  }
  const skillMap = skillsByName instanceof Map ? skillsByName : new Map((skillsByName || []).map((s) => [s.name, s]));
  const selected = customSkills.map((s) => typeof s === "string" ? s : s.name);
  const selectedSet = new Set(selected);
  const visible = (name) => !!skillMap.get(name)?.showOnHive;
  const skills = selected.filter((name) => visible(name)).map((name) => ({
    kind: "skill", key: `skill-${name}`, id: name, skill: skillMap.get(name),
    label: skillMap.get(name).hiveLabel || name.slice(0, 4).toUpperCase(),
    added: editing && !baselineSkills.includes(name), removed: false,
    tip: skillMap.get(name).description || name,
  }));
  if (editing) {
    for (const [index, name] of baselineSkills.entries()) {
      if (selectedSet.has(name) || !visible(name)) continue;
      const item = { kind: "skill", key: `skill-${name}`, id: name, skill: skillMap.get(name),
        label: skillMap.get(name).hiveLabel || name.slice(0, 4).toUpperCase(), added: false, removed: true,
        tip: skillMap.get(name).description || name };
      skills.splice(Math.min(index, skills.length), 0, item);
    }
  }
  rows.push(...skills);
  if (rows.length <= MAX_HARNESS_HEXES) return rows;
  const rest = rows.slice(MAX_HARNESS_HEXES - 1);
  return [...rows.slice(0, MAX_HARNESS_HEXES - 1), {
    kind: "more", key: "more", label: `+${rest.length}`, rest,
    tip: `${rest.length} more: ${rest.map((item) => item.kind === "skill" ? `skill ${item.id}` : item.tip).join(", ")}`,
  }];
}
