const SESSION_KEY_PREFIX = "agenthive-terminal-session:";

export function readTerminalSession(instanceId, storage = globalThis.sessionStorage) {
  try { return storage?.getItem(`${SESSION_KEY_PREFIX}${instanceId}`) || "agent"; }
  catch { return "agent"; }
}

export function rememberTerminalSession(instanceId, session, storage = globalThis.sessionStorage) {
  try { storage?.setItem(`${SESSION_KEY_PREFIX}${instanceId}`, session); }
  catch { /* Storage can be unavailable in restricted browser contexts. */ }
}

export function resolveTerminalSession(saved, sessions) {
  return sessions.includes(saved) ? saved : "agent";
}
