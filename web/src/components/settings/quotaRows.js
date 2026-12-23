// Row model of the "Agent quota and owners" card (#1195): the Owners table
// with an Agent limit column. A limit is one of three states:
//   default -- no override entry: the owner gets the default limit;
//   none    -- an override of null: no limit;
//   number  -- an override with that number.
// Overrides whose subject owns nothing are rows too, so none is hidden.

export const LIMIT_DEFAULT = "default";
export const LIMIT_NONE = "none";
export const LIMIT_NUMBER = "number";

const has = (obj, key) => Object.prototype.hasOwnProperty.call(obj || {}, key);

export function limitState(overrides, subject) {
  if (!has(overrides, subject)) return { mode: LIMIT_DEFAULT, value: "" };
  const v = overrides[subject];
  return v == null ? { mode: LIMIT_NONE, value: "" } : { mode: LIMIT_NUMBER, value: String(v) };
}

// quotaRows merges the owners list (GET /api/owners) with the quota
// settings' overrides. Admins and the "none:" pseudo-owner (agents left
// from auth.mode: none) are read-only: admins are never limited and
// nobody signs in as "none:". An override already stored for either is
// kept as it is. "none:" is hidden when it owns nothing at all.
const ownsSomething = (o) => !!(o.instances || o.agentsUsed || o.credentials || o.repositories || o.savedConfigs);

export function quotaRows(owners, overrides) {
  const rows = [];
  const seen = new Set();
  for (const o of owners || []) {
    if (o.subject === "none:" && !ownsSomething(o) && !has(overrides, o.subject)) continue;
    seen.add(o.subject);
    const unowned = o.subject === "none:";
    rows.push({
      subject: o.subject,
      name: unowned ? "unowned (from auth.mode: none)" : o.name || o.email || "",
      email: o.email || "",
      owner: o,
      admin: o.role === "admin",
      unowned,
      orphan: false,
      readOnly: o.role === "admin" || unowned,
      agentsUsed: o.agentsUsed || 0,
      limit: limitState(overrides, o.subject),
    });
  }
  for (const subject of Object.keys(overrides || {}).sort()) {
    if (seen.has(subject)) continue;
    rows.push({ subject, name: "", email: "", owner: null, admin: false, unowned: subject === "none:", orphan: true, readOnly: false, agentsUsed: 0, limit: limitState(overrides, subject) });
  }
  return rows;
}

// setRowLimit sets one row's limit, adding an override-only row when the
// subject has none yet ("Add limit for…").
export function setRowLimit(rows, subject, limit) {
  if (rows.some((r) => r.subject === subject)) {
    return rows.map((r) => (r.subject === subject && !r.readOnly ? { ...r, limit } : r));
  }
  return [...rows, { subject, name: "", email: "", owner: null, admin: false, unowned: false, orphan: true, readOnly: false, agentsUsed: 0, limit }];
}

// removeOverride drops an override-only row; for an owner's row it goes
// back to the default limit.
export function removeOverride(rows, subject) {
  return rows
    .filter((r) => !(r.subject === subject && r.orphan))
    .map((r) => (r.subject === subject ? { ...r, limit: { mode: LIMIT_DEFAULT, value: "" } } : r));
}

export function parseLimit(text) {
  const s = String(text ?? "").trim();
  if (!/^\d+$/.test(s)) return null;
  const n = Number(s);
  return n <= 10000 ? n : null;
}

// rowsError returns the first problem that blocks Save, or "".
export function rowsError(defaultLimit, rows) {
  if (String(defaultLimit ?? "").trim() !== "" && parseLimit(defaultLimit) == null) return "Default limit must be a whole number from 0 to 10000, or empty for no limit.";
  for (const r of rows) {
    if (r.limit.mode === LIMIT_NUMBER && parseLimit(r.limit.value) == null) return `Agent limit for ${r.subject} must be a whole number from 0 to 10000.`;
  }
  return "";
}

// quotaPayload is the body of PUT /api/settings/agent-quota.
export function quotaPayload(defaultLimit, rows) {
  const overrides = {};
  for (const r of rows) {
    if (r.limit.mode === LIMIT_NONE) overrides[r.subject] = null;
    else if (r.limit.mode === LIMIT_NUMBER) overrides[r.subject] = parseLimit(r.limit.value);
  }
  const d = String(defaultLimit ?? "").trim();
  return { defaultLimit: d === "" ? null : parseLimit(d), overrides };
}
