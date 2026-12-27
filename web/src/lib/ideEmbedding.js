export function ideSurface(instance) {
  return (instance?.surfaceUrls || []).find((surface) => surface.capability === "code-server" && surface.key === "ide");
}

export function canEmbedIDE(instance, locationOrigin = window.location.origin) {
  const surface = ideSurface(instance);
  return Boolean(surface?.url && surface.frameOrigin && surface.frameOrigin === locationOrigin);
}
