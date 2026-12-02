export const TERMINAL_COPY_LIMIT = 8 * 1024 * 1024;

export function releaseEdge(rect, clientY) {
  if (clientY < rect.top) return "top";
  if (clientY > rect.bottom) return "bottom";
  return "inside";
}

export function terminalClipboardAction(text) {
  return typeof text === "string" && new TextEncoder().encode(text).length > TERMINAL_COPY_LIMIT ? "history" : "copy";
}
