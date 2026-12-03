// URL validation shared by the terminal link handlers.
// Used by both the TTY bridge (AgentTerminalPage, ttyd_hook) and the
// Bash tab (ExecTerminal's WebLinksAddon).

const MAX_URL_LENGTH = 2048;

/**
 * Validate a URL for safe opening in a new browser tab.
 * Returns the URL string if valid, or null if it should be rejected.
 *
 * Rules:
 * - Must parse with new URL()
 * - Only http: or https: schemes
 * - At most 2048 characters
 * - No user credentials (user:pass@)
 *
 * Rejected URLs produce a console.warn naming only the scheme.
 */
export function validateOpenUrl(url) {
  if (typeof url !== "string") return null;
  if (url.length > MAX_URL_LENGTH) {
    console.warn("[ah-open-url] URL too long");
    return null;
  }
  let parsed;
  try {
    parsed = new URL(url);
  } catch {
    console.warn("[ah-open-url] not a valid URL");
    return null;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    console.warn("[ah-open-url] rejected scheme: " + parsed.protocol.replace(":", ""));
    return null;
  }
  if (parsed.username || parsed.password) {
    console.warn("[ah-open-url] rejected URL with credentials");
    return null;
  }
  return url;
}
