export function requiredEnvCredentialKeys(capabilities = {}, catalog = {}) {
  return Object.entries(capabilities).flatMap(([id]) => {
    const cap = Array.isArray(catalog) ? catalog.find((item) => item.id === id) : catalog[id];
    return (cap?.requires?.envCredentialKeys || []).map((key) => ({ capabilityId: id, key }));
  });
}

export function missingEnvCredentialKeys(required = [], selectedIds = [], credentials = []) {
  const keys = new Set(credentials.filter((credential) => selectedIds.includes(credential.id) && credential.kind === "env").flatMap((credential) => credential.envKeys || []));
  return required.filter(({ key }) => !keys.has(key));
}
