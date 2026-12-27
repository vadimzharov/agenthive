export const FOCUS_MODE_KEY = "agenthive.focusMode";
export const FOCUS_PILL_FADE_DELAY_MS = 2000;
const FOCUS_TABS = new Set(["terminal", "shell", "browser", "ide"]);

export function focusAvailableForTab(tab) {
  return FOCUS_TABS.has(tab || "terminal");
}

export function focusChromeForTab(tab) {
  return tab === "ide" ? "bar" : "pill";
}

export function readFocusMode(storage = globalThis.localStorage) {
  try {
    return storage?.getItem(FOCUS_MODE_KEY) === "1";
  } catch {
    return false;
  }
}

export function writeFocusMode(enabled, storage = globalThis.localStorage) {
  try {
    storage?.setItem(FOCUS_MODE_KEY, enabled ? "1" : "0");
  } catch {
    // Storage can be disabled (for example, in private browsing mode).
  }
}

export function shouldFadeFocusPill(elapsedMs, reducedMotion = false) {
  return !reducedMotion && elapsedMs >= FOCUS_PILL_FADE_DELAY_MS;
}

export function focusPillOpacity(faded, pointerNear = false, focused = false) {
  return faded && !pointerNear && !focused ? 0.18 : 1;
}
