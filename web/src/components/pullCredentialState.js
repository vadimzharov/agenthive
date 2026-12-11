export function pullCredentialIsUnknown(id, credentials = []) {
  return Boolean(id) && !credentials.some((credential) => credential.id === id);
}
