export const ENV_KEY_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

/* ------------------------------------------------------------------ */
/*  Shared bulk-text helpers for env variables                         */
/* ------------------------------------------------------------------ */

/**
 * Parse a block of KEY=VALUE lines (one per line) into rows.
 *
 * Rules:
 *  - Blank lines and lines whose first non-whitespace is '#' are skipped.
 *  - An optional leading "export " is stripped.
 *  - The first '=' splits key from value; later '=' belong to the value.
 *  - A value wrapped in matching single or double quotes has the quotes removed.
 *  - CRLF line endings are accepted.
 *  - Parse errors carry a 1-based line number.
 */
export function parseEnvPaste(text) {
  return text
    .replace(/\r\n/g, "\n")
    .split("\n")
    .map((rawLine, idx) => {
      const lineNum = idx + 1;
      const trimmed = rawLine.trim();
      // skip blanks and comments
      if (trimmed === "" || trimmed.startsWith("#")) return null;
      // strip optional "export "
      let stripped = trimmed;
      if (stripped.startsWith("export ")) stripped = stripped.slice(7);
      const at = stripped.indexOf("=");
      if (at < 0) throw new Error(`Line ${lineNum}: expected KEY=VALUE`);
      const key = stripped.slice(0, at).trim();
      let value = stripped.slice(at + 1);
      // strip matching quotes around the value
      if (value.length >= 2) {
        if ((value[0] === '"' && value[value.length - 1] === '"') ||
            (value[0] === "'" && value[value.length - 1] === "'")) {
          value = value.slice(1, -1);
        }
      }
      return { key, value, unchanged: false };
    })
    .filter(Boolean);
}

/**
 * Format rows back into KEY=VALUE text.
 * Values that contain leading/trailing spaces, '#', or newlines are quoted
 * (double-quoted) so they round-trip correctly.
 */
export function formatEnvLines(rows) {
  return rows
    .filter((r) => r.key !== "")
    .map((r) => {
      const key = r.key;
      const value = r.value ?? "";
      // Quote if the value would be ambiguous without quotes
      if (needsQuoting(value)) {
        // Wrap in the quote character the value doesn't start with, so a
        // value that itself starts and ends with quotes keeps them.
        const q = value.startsWith('"') ? "'" : '"';
        return `${key}=${q}${value}${q}`;
      }
      return `${key}=${value}`;
    })
    .join("\n");
}

function needsQuoting(value) {
  if (value === "") return false;
  if (value !== value.trim()) return true;
  if (value.includes("#")) return true;
  if (value.includes("\n")) return true;
  // A value that starts and ends with the same quote would lose those
  // quotes when parsed back.
  if (value.length >= 2 && (value[0] === '"' || value[0] === "'") && value[0] === value[value.length - 1]) return true;
  return false;
}

/**
 * Check if any row has a multi-line value. Returns the first offending key
 * or null if all values are single-line.
 */
export function firstMultiLineKey(rows) {
  for (const row of rows) {
    if (row.value && row.value.includes("\n")) return row.key;
  }
  return null;
}

/* ------------------------------------------------------------------ */
/*  Paste-into-key-field shortcut (existing behaviour)                 */
/* ------------------------------------------------------------------ */

export function insertPastedRows(rows, index, text) {
  const pasted = parseEnvPaste(text);
  const target = rows[index];
  const replaceTarget = target && target.key === "" && !target.unchanged;
  const insertAt = replaceTarget ? index : index + 1;
  const next = [...rows];
  next.splice(insertAt, replaceTarget ? 1 : 0, ...pasted);
  return next;
}

/* ------------------------------------------------------------------ */
/*  Validation                                                         */
/* ------------------------------------------------------------------ */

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
