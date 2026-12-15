import { ownerLabel } from "./owner.js";

export function buildOwnerSuggestions(owners) {
  const bySubject = new Map();
  for (const owner of owners || []) {
    if (!owner.canSignIn || !owner.subject || owner.subject === "none:") continue;
    const label = [owner.name, owner.email].filter(Boolean).join(" · ") || ownerLabel(owner.subject);
    bySubject.set(owner.subject, { subject: owner.subject, label });
  }
  return [{ subject: "none:", label: "Unowned" }, ...bySubject.values()];
}

export async function loadOwnerSuggestions(listOwners) {
  try {
    return buildOwnerSuggestions(await listOwners());
  } catch {
    return [];
  }
}
