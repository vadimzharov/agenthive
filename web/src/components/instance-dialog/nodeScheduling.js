export const MAX_NODE_SCHEDULING_ROWS = 20;

export function nodeSchedulingPayload(enabled, nodeSelectorRows = [], tolerations = []) {
  if (!enabled) return {};
  const nodeSelector = {};
  for (const row of nodeSelectorRows) {
    const key = (row?.key || "").trim();
    const value = row?.value ?? "";
    if (key) nodeSelector[key] = value;
  }
  return {
    nodeSelector,
    tolerations: tolerations.map((row) => ({
      key: row.key || "",
      operator: row.operator || "Equal",
      value: row.value || "",
      effect: row.effect || "",
      ...(row.effect === "NoExecute" && row.tolerationSeconds !== "" && row.tolerationSeconds != null
        ? { tolerationSeconds: Number(row.tolerationSeconds) }
        : {}),
    })),
  };
}

export function validateNodeSchedulingRows(nodeSelectorRows = [], tolerations = []) {
  if (nodeSelectorRows.length > MAX_NODE_SCHEDULING_ROWS) return `Use at most ${MAX_NODE_SCHEDULING_ROWS} node selector entries`;
  if (tolerations.length > MAX_NODE_SCHEDULING_ROWS) return `Use at most ${MAX_NODE_SCHEDULING_ROWS} tolerations`;
  const keys = new Set();
  for (const [index, row] of nodeSelectorRows.entries()) {
    const key = (row?.key || "").trim();
    if (!key && !(row?.value || "")) continue;
    if (!key) return `Node selector ${index + 1}: key is required`;
    if (keys.has(key)) return `Node selector key "${key}" is duplicated`;
    keys.add(key);
  }
  for (const [index, row] of tolerations.entries()) {
    const op = row?.operator || "Equal";
    const prefix = `Toleration ${index + 1}`;
    if (!row?.key && op !== "Exists") return `${prefix}: an empty key requires operator Exists`;
    if (op === "Exists" && row?.value) return `${prefix}: value must be empty with operator Exists`;
    if (row?.tolerationSeconds !== "" && row?.tolerationSeconds != null && row?.effect !== "NoExecute") return `${prefix}: toleration seconds only apply with effect NoExecute`;
  }
  return "";
}
