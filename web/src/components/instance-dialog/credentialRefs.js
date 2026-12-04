export function credentialRefState(refs, kind, id, available) {
  const ref = (refs || []).find((item) => item.kind === kind && item.id === id);
  if (ref) return ref.state;
  return available ? "available" : "deleted";
}

export function classifyCredentialRefs(refs, kind, ids, availableIds) {
  const available = new Set(availableIds || []);
  return ids.map((id) => ({ id, state: credentialRefState(refs, kind, id, available.has(id)) }));
}
