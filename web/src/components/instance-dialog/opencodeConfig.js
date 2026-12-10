export function opencodeIsReadOnly(editing, adapter) {
  return editing && adapter === "opencode";
}

export function stripOpencodeSeedUpdateFields(payload, forCreate, adapter) {
  if (forCreate || adapter !== "opencode") return payload;
  const next = { ...payload };
  delete next.opencodeConfigJson;
  delete next.llmBaseUrl;
  delete next.llmModels;
  return next;
}

export function opencodeConfigDisplayPath(definition) {
  const file = definition?.files?.find((entry) => entry.fromAdapter)?.path;
  if (!file) return "opencode.json";
  const home = definition?.user?.home;
  return home && file.startsWith(`${home}/`) ? `~/${file.slice(home.length + 1)}` : file;
}
