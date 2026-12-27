export function ideSurface(instance) {
  return (instance?.surfaceUrls || []).find((surface) => surface?.capability === "code-server" && surface.key === "ide");
}

export function canEmbedIDE(instance, locationOrigin = globalThis.location?.origin || "", authMode = "") {
  const surface = ideSurface(instance);
  const hasIssue = (instance?.surfaceAuthIssues || []).some((item) => item.capability === "code-server" && item.key === "ide");
  return Boolean(surface?.url && surface.auth === "agenthive" && authMode !== "none" && !hasIssue && surface.frameOrigin && surface.frameOrigin === locationOrigin);
}

export function ideEmbeddingReason(instance, locationOrigin = globalThis.location?.origin || "", authMode = "", sessionError = "") {
  const surface = ideSurface(instance);
  if (!surface?.url) return "Set an external URL for the IDE to open it here.";
  if (surface.auth !== "agenthive") return "Switch the IDE to AgentHive sign-in to use it here.";
  const issue = (instance?.surfaceAuthIssues || []).find((item) => item.capability === "code-server" && item.key === "ide");
  if (issue?.reason) return issue.reason;
  if (authMode === "none") return "AgentHive sign-in is not available on this install.";
  if (sessionError) return `Could not verify the AgentHive session: ${sessionError}`;
  if (surface.frameOrigin && surface.frameOrigin !== locationOrigin) return "Open AgentHive at its main URL to embed the IDE.";
  return "The IDE can't be embedded at this address. Open it in a new tab instead.";
}

export function shouldMountIDEFrame(openedForID, instanceID, embeddable, running, sessionPassed) {
  return openedForID === instanceID && embeddable && running && sessionPassed;
}

export function shouldResetOpenedIDE(openedForID, instanceID, embeddable) {
  return openedForID === instanceID && !embeddable;
}
