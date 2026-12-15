import { parse, stringify } from "yaml";

export function yamlWithExtraPath(document, value) {
  const parsed = parse(document);
  parsed.spec.install = { ...parsed.spec.install, extraPath: value.split("\n").map((entry) => entry.trim()).filter(Boolean) };
  if (!parsed.spec.install.extraPath.length) delete parsed.spec.install.extraPath;
  return stringify(parsed, { lineWidth: 0 });
}
