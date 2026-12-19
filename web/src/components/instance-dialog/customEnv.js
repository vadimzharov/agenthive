export const MAX_CUSTOM_ENV_VARS = 10;
export const MAX_CUSTOM_ENV_VALUE_BYTES = 4 * 1024;
const ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;

export function validateCustomEnvRows(rows = []) {
  if (rows.length > MAX_CUSTOM_ENV_VARS) return `Use at most ${MAX_CUSTOM_ENV_VARS} environment variables`;
  const seen = new Set();
  for (const [index, row] of rows.entries()) {
    if (row?.bulkError) return row.bulkError;
    const name = row?.name || "";
    const value = row?.value || "";
    if (!ENV_NAME.test(name)) return `Variable ${index + 1}: name must match [A-Za-z_][A-Za-z0-9_]*`;
    if (seen.has(name)) return `Variable name "${name}" is duplicated`;
    seen.add(name);
    if (new TextEncoder().encode(value).length > MAX_CUSTOM_ENV_VALUE_BYTES) return `Value for "${name}" must be at most 4 KiB`;
  }
  return "";
}

export function customEnvPayload(currentRows = [], baselineRows = [], isCreate = false) {
  if (isCreate) return { env: currentRows.map(({ name, value }) => ({ name, value })) };
  if (JSON.stringify(currentRows) === JSON.stringify(baselineRows)) return {};
  return { env: currentRows.map(({ name, value }) => ({ name, value })) };
}

export function customEnvDiff(before = [], after = []) {
  const oldByName = new Map(before.map(({ name, value }) => [name, value]));
  const newByName = new Map(after.map(({ name, value }) => [name, value]));
  const rows = [];
  for (const name of oldByName.keys()) {
    if (!newByName.has(name)) rows.push({ name, kind: "removed" });
    else if (oldByName.get(name) !== newByName.get(name)) rows.push({ name, kind: "changed" });
  }
  for (const name of newByName.keys()) if (!oldByName.has(name)) rows.push({ name, kind: "added" });
  return rows;
}
