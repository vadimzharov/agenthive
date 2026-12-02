export const SIDEBAR_COLLAPSED_KEY = "agenthive.sidebarCollapsed";

export function readSidebarCollapsed(storage = globalThis.localStorage) {
  try {
    return storage?.getItem(SIDEBAR_COLLAPSED_KEY) === "1";
  } catch {
    return false;
  }
}

export function writeSidebarCollapsed(collapsed, storage = globalThis.localStorage) {
  try {
    storage?.setItem(SIDEBAR_COLLAPSED_KEY, collapsed ? "1" : "0");
  } catch {
    // Storage can be disabled (for example, in private browsing mode).
  }
}
