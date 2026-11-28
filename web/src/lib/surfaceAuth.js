export const SURFACE_AUTH = {
  tty: { username: "admin", passwordKey: "serverPassword" },
  ui: { username: "opencode", passwordKey: "serverPassword" },
  browser: { username: "admin", passwordKey: "browserPassword" },
  ide: { username: null, passwordKey: "codeServerPassword" },
};

export function passwordButtons(instance) {
  const agentType = instance.spec.agentType || "opencode";
  const hasTTY = !!instance.terminalEnabled && !instance.spec.opencodeTerminalEnabled;
  const ttyUrl = hasTTY ? instance.url : instance.opencodeTerminalUrl;
  const uiUrl = hasTTY ? "" : instance.url;
  const surfaces = [];

  if (ttyUrl) surfaces.push("tty");
  if (uiUrl) surfaces.push("ui");
  if (instance.browserUrl) surfaces.push("browser");
  if (instance.codeServerUrl) surfaces.push("ide");

  const grouped = new Map();
  for (const surface of surfaces) {
    const auth = SURFACE_AUTH[surface];
    if (surface === "ui" && agentType !== "opencode") continue;
    const group = grouped.get(auth.passwordKey) || { passwordKey: auth.passwordKey, surfaces: [] };
    group.surfaces.push(surface);
    grouped.set(auth.passwordKey, group);
  }

  return [...grouped.values()].map(({ passwordKey, surfaces: groupSurfaces }) => {
    const usernames = groupSurfaces.map((surface) => SURFACE_AUTH[surface].username);
    let label;
    if (passwordKey === "serverPassword") {
      label = groupSurfaces.includes("ui") && groupSurfaces.includes("tty")
        ? "Copy UI/TTY password"
        : groupSurfaces.includes("ui")
          ? "Copy UI password"
          : "Copy TTY password";
    } else if (passwordKey === "browserPassword") {
      label = "Copy browser password";
    } else {
      label = "Copy IDE password";
    }
    return { label, passwordKey, usernames };
  });
}
