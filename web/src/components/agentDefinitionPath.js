import { parse, stringify } from "yaml";

export function yamlWithExtraPath(document, value) {
  const parsed = parse(document);
  parsed.spec.install = { ...parsed.spec.install, extraPath: extraPathEntries(value) };
  if (!parsed.spec.install.extraPath.length) delete parsed.spec.install.extraPath;
  return stringify(parsed, { lineWidth: 0 });
}

export function extraPathEntries(text) {
  return text.split("\n").map((entry) => entry.trim()).filter(Boolean);
}

// extraPathText keeps what the user is typing (an empty last line, spaces)
// as long as it still means the list stored in the YAML; otherwise it shows
// the YAML's list, e.g. after the YAML itself was edited.
export function extraPathText(draft, entries = []) {
  if (draft !== null && JSON.stringify(extraPathEntries(draft)) === JSON.stringify(entries)) return draft;
  return entries.join("\n");
}
