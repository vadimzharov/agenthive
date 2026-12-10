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
  const configPath = definition?.paths?.config?.replace(/\/$/, "");
  const file = configPath ? `${configPath}/opencode.json` : "";
  if (!file) return "opencode.json";
  const home = definition?.user?.home || /^\/home\/[^/]+/.exec(file)?.[0];
  return home && file.startsWith(`${home}/`) ? `~/${file.slice(home.length + 1)}` : file;
}
