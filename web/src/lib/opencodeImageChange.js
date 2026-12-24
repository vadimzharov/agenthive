export function opencodeEditImageChange(instance, imageRepository, imageTag) {
  if (!instance || instance.spec?.mode === "task") return null;
  const existing = instance.agentImageChange;
  const from = existing?.from || (instance.spec?.imageRepository && instance.spec?.imageTag ? `${instance.spec.imageRepository}:${instance.spec.imageTag}` : "ghcr.io/anomalyco/opencode:1.19.6");
  const to = imageRepository && imageTag ? `${imageRepository}:${imageTag}` : existing?.to || "ghcr.io/anomalyco/opencode:2.6.7";
  if (!from || !to || from === to) return null;
  const version = (ref) => {
    if (ref.includes("@")) return null;
    const tag = ref.slice(ref.lastIndexOf(":") + 1);
    const match = tag.match(/^v?(\d+)\.(\d+)\.(\d+)(?:$|[-+])/);
    return match ? { major: Number(match[1]), text: tag.replace(/^v/, "") } : null;
  };
  const a = version(from);
  const b = version(to);
  if (!a || !b) return { from, to, warning: { code: "opencode-version-unknown" } };
  if (a.major === 1 && b.major === 2) return { from, to, warning: { code: "opencode-v1-to-v2", fromVersion: a.text, toVersion: b.text } };
  return null;
}
