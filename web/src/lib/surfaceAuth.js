export const SURFACE_AUTH = {
  tty: { username: "admin", passwordKey: "serverPassword" },
  ui: { username: "opencode", passwordKey: "serverPassword" },
  browser: { username: "admin", passwordKey: "browserPassword" },
  ide: { username: null, passwordKey: "codeServerPassword" },
};

export function surfaceUrls(instance) {
  const mainIsTTY = ["claude", "codex"].includes(instance.spec.agentType) || instance.spec.capabilities?.terminal != null;
  return {
    terminal: { href: mainIsTTY ? instance.url : instance.opencodeTerminalUrl, surface: "tty" },
    webUi: { href: mainIsTTY ? "" : instance.url, surface: "ui" },
    browser: { href: instance.browserUrl, surface: "browser" },
    ide: { href: instance.codeServerUrl, surface: "ide" },
  };
}

export function passwordButtons(instance) {
  const agentType = instance.spec.agentType || "opencode";
  const urls = surfaceUrls(instance);
  const surfaces = [];

  if (urls.terminal.href) surfaces.push("tty");
  if (urls.webUi.href) surfaces.push("ui");
  if (urls.browser.href) surfaces.push("browser");
  if (urls.ide.href) surfaces.push("ide");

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
