export const ENV_KEY_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

export function parseEnvPaste(text) {
  return text.split(/\r?\n/).filter((line) => line.trim()).map((line) => {
    const at = line.indexOf("=");
    if (at < 0) throw new Error(`Expected KEY=VALUE: ${line}`);
    return { key: line.slice(0, at).trim(), value: line.slice(at + 1), unchanged: false };
  });
}

export function insertPastedRows(rows, index, text) {
  const pasted = parseEnvPaste(text);
  const target = rows[index];
  const replaceTarget = target && target.key === "" && !target.unchanged;
  const insertAt = replaceTarget ? index : index + 1;
  const next = [...rows];
  next.splice(insertAt, replaceTarget ? 1 : 0, ...pasted);
  return next;
}

export function validateEnvRows(rows) {
  const seen = new Set();
  for (const { key } of rows) {
    if (!ENV_KEY_RE.test(key)) return `Invalid environment key: ${key}`;
    if (seen.has(key)) return `Duplicate environment key: ${key}`;
    seen.add(key);
  }
  return "";
}

export function serializeEnvRows(rows) {
  const error = validateEnvRows(rows);
  if (error) throw new Error(error);
  return Object.fromEntries(rows.map(({ key, value, unchanged }) => [key, unchanged ? null : value]));
}
