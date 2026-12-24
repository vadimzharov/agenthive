// Keep credentials already attached to an edited agent available so users can
// undo a removal before saving, even when those credentials are not attachable
// to a new agent.
export function mergeAttachedCredentials(available, attachedRefs) {
  const merged = [...(available || [])];
  const ids = new Set(merged.map((credential) => credential.id));
  for (const ref of attachedRefs || []) {
    if (!ref?.id || ref.state === "deleted" || ids.has(ref.id)) continue;
    merged.push({
      id: ref.id,
      name: ref.name || ref.id,
      kind: ref.kind,
      owner: null,
      shared: false,
      envKeys: ref.kind === "env" ? (Array.isArray(ref.envKeys) ? ref.envKeys : null) : [],
      reservedKeys: [],
      registryServer: "",
      fileName: "",
      envVar: "",
      description: "",
    });
    ids.add(ref.id);
  }
  return merged;
}
