export function customiseTemplate(template, values = {}, credentials = [], gateways = []) {
  const needs = template?.parameters?.find((parameter) => parameter.field === "credentials")?.needs || [];
  const selected = needs.map((need) => ({ need, credential: credentials.find((item) => item.id === values.credentials?.[need.id]) })).filter(({ credential }) => credential);
  const fixed = template?.instance || {};
  const overrides = {
    envCredentialIds: [...(fixed.envCredentialIds || [])],
    envCredentialNames: [...(fixed.envCredentialNames || [])],
    fileCredentialIds: [...(fixed.fileCredentialIds || [])],
    fileCredentialNames: [...(fixed.fileCredentialNames || [])],
  };
  for (const { need, credential } of selected) {
    if (need.kind === "ssh") {
      overrides.sshCredentialId = credential.id;
      overrides.sshCredentialName = credential.name;
    } else if (need.kind === "env" || need.kind === "file") {
      const idsKey = need.kind === "env" ? "envCredentialIds" : "fileCredentialIds";
      const namesKey = need.kind === "env" ? "envCredentialNames" : "fileCredentialNames";
      if (!overrides[idsKey].includes(credential.id)) {
        overrides[idsKey].push(credential.id);
        overrides[namesKey].push(credential.name);
      }
    }
  }
  const gateway = gateways.find((item) => item.name === values.llmGateway);
  if (gateway) {
    overrides.llmBaseUrl = gateway.baseUrl;
    // The form edits models as text, one per line.
    overrides.llmModels = (gateway.models || []).join("\n");
    if ((template?.instance?.agentType || "") === "opencode") overrides.llmSetDefault = true;
  }
  const registryCredentialIds = [...(fixed.capabilities?.buildkit?.registryCredentialIds || [])];
  for (const { need, credential } of selected) {
    if (need.kind === "registry" && !registryCredentialIds.includes(credential.id)) registryCredentialIds.push(credential.id);
  }
  return { overrides, registryCredentialIds };
}
