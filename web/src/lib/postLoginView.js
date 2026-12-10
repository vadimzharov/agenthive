import { parseLocation } from "./router.js";

/**
 * Decide which view to navigate to after a successful login.
 *
 * @param {string|null} savedPath - The saved login redirect path (from router.getLoginRedirect)
 * @param {object|null} parsedView - The current parsed view from the URL
 * @returns {object} The view object to navigate to
 */
export function postLoginView(savedPath, parsedView) {
  // If there's a saved redirect and it parses to a valid non-login view, use it.
  if (savedPath) {
    const target = parseLocation(savedPath);
    if (target && target.type !== "login") {
      return target;
    }
  }
  // Fallback: always go to /agents.
  return { type: "agents" };
}
