// Pure helpers for editing an AgentCapabilitySpec draft section by section.
// Structured sections (settings, fleetSettings, secrets, chart, …) are edited
// as one JSON text each, so arrays stay arrays and a section can be added or
// removed. The text is kept as typed; only a successful parse reaches the draft.

// The text shown for a section value: pretty JSON, or "" when absent.
export function sectionText(value) {
  if (value === undefined || value === null) return "";
  return JSON.stringify(value, null, 2);
}

// Parse a section's text. Empty text means "remove the section".
// Returns { value, error }: error is a message when the text isn't valid JSON.
export function parseSectionText(text) {
  if (!text || !text.trim()) return { value: undefined, error: null };
  try {
    return { value: JSON.parse(text), error: null };
  } catch (err) {
    return { value: undefined, error: err.message };
  }
}

// A copy of draft with key set to value, or removed when value is undefined.
export function setSection(draft, key, value) {
  const next = { ...(draft || {}) };
  if (value === undefined) delete next[key];
  else next[key] = value;
  return next;
}
