export function defaultBuildTag(recipe, date = new Date()) {
  const stamp = date.toISOString().slice(0, 16).replace(/[-T:]/g, "");
  return `${recipe}-${stamp.slice(0, 8)}-${stamp.slice(8)}`;
}

export function formatBuildDuration(startedAt, finishedAt, now = Date.now()) {
  const start = Date.parse(startedAt);
  const end = finishedAt ? Date.parse(finishedAt) : now;
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start) return "—";
  const seconds = Math.floor((end - start) / 1000);
  const minutes = Math.floor(seconds / 60);
  return minutes ? `${minutes}m ${seconds % 60}s` : `${seconds}s`;
}

export function buildOwnerLabel(subject) {
  const value = String(subject || "");
  if (!value || value === "none:") return "—";
  const separator = value.indexOf(":");
  return separator >= 0 ? value.slice(separator + 1) : value;
}

export function dockerfileLineFromError(error) {
  const match = String(error || "").match(/Dockerfile:(\d+)/);
  return match ? Number(match[1]) : null;
}

export function buildReference(target, repository, tag) {
  const registry = String(target || "").replace(/^https?:\/\//, "").replace(/\/+$/, "");
  return `${registry}/${String(repository || "").replace(/^\/+/, "")}:${tag}`;
}

export function buildDigestReference(reference, digest) {
  if (!digest && reference.includes("@")) return reference;
  if (!digest) return "";
  const image = reference.split("@")[0];
  const lastColon = image.lastIndexOf(":");
  return `${lastColon >= 0 ? image.slice(0, lastColon) : image}@${digest}`;
}

export function buildTagReference(reference) {
  return String(reference || "").split("@")[0];
}

export function catalogPrefill(build, repository, digest = false) {
  const ref = digest ? buildDigestReference(build.reference, build.digest) : buildTagReference(build.reference);
  const withoutDigest = ref.split("@")[0];
  const colon = withoutDigest.lastIndexOf(":");
  return {
    name: build.recipe,
    repository: colon >= 0 ? withoutDigest.slice(0, colon) : withoutDigest,
    tag: colon >= 0 ? withoutDigest.slice(colon + 1) : "",
    description: "",
    isDefault: false,
    sourceBuild: build.id,
  };
}

export function agentOverridePayload(build) {
  if (!build?.definitionID || !String(build.reference || "").includes("@sha256:")) return null;
  return { reference: build.reference, cliVersion: build.cliVersion || build.CLIVersion || "", buildId: build.id };
}

export function agentOverrideVersionWarning(override, pinnedVersion) {
  if (!override?.cliVersion) return "version unknown";
  return pinnedVersion && override.cliVersion !== pinnedVersion
    ? `Image contains CLI ${override.cliVersion}; definition pins ${pinnedVersion}.`
    : "";
}
