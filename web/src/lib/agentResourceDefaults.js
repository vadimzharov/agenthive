// Settings → Agent resources (#957). GET /api/agent-resource-defaults returns,
// per definition, the effective values (requestsCpu, …: fleet value, else the
// definition's) and the fleet values alone (fleetRequestsCpu, …; omitted when
// unset). The tile edits only the fleet values: an empty field follows the
// definition, and its placeholder shows the definition's value.
export const RESOURCE_FIELDS = [
  { key: "requestsCpu", fleet: "fleetRequestsCpu", label: "CPU request" },
  { key: "requestsMemory", fleet: "fleetRequestsMemory", label: "Memory request" },
  { key: "limitsCpu", fleet: "fleetLimitsCpu", label: "CPU limit" },
  { key: "limitsMemory", fleet: "fleetLimitsMemory", label: "Memory limit" },
];

export function resourceTileRows(items) {
  return (items || []).map((item) => {
    const row = { agentType: item.agentType, displayName: item.displayName || item.agentType, orphan: !!item.orphan, values: {}, placeholders: {} };
    for (const f of RESOURCE_FIELDS) {
      const fleet = item[f.fleet] || "";
      row.values[f.key] = fleet;
      // With a fleet value set the effective value is the fleet's own, so
      // the definition's value isn't known here; the placeholder only shows
      // when the field is empty, and then effective = definition.
      row.placeholders[f.key] = fleet ? "" : `${item[f.key] || "not set"} (definition)`;
    }
    return row;
  });
}

export function resourceTileSavePayload(rows) {
  return (rows || [])
    .filter((row) => !row.orphan)
    .map((row) => {
      const out = { agentType: row.agentType };
      for (const f of RESOURCE_FIELDS) out[f.key] = String(row.values?.[f.key] ?? "").trim();
      return out;
    });
}
