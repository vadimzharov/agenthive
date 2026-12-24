export function opencodeUpgradeWarningText(change) {
  const warning = change?.warning;
  if (!warning) return "";
  if (warning.code === "opencode-v1-to-v2") {
    return `This agent moves from opencode ${warning.fromVersion} to ${warning.toVersion}. Its sessions are kept. If you go back to 1.x later, sessions created on 2.x are lost. Make a backup first.`;
  }
  if (warning.code === "opencode-version-unknown") {
    return "This update changes the opencode image, but its version is unknown. Make a backup first in case you need to go back.";
  }
  return "";
}
