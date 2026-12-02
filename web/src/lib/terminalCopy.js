export const TERMINAL_COPY_LIMIT = 8 * 1024 * 1024;

export function releaseEdge(rect, clientY) {
  if (clientY < rect.top) return "top";
  if (clientY > rect.bottom) return "bottom";
  return "inside";
}

export function sgrMouseRelease(col, row) {
  const safeCell = (value) => Number.isFinite(value) ? Math.max(1, Math.trunc(value)) : 1;
  return `\x1b[<0;${safeCell(col)};${safeCell(row)}m`;
}

export function terminalClipboardAction(text) {
  return typeof text === "string" && new TextEncoder().encode(text).length > TERMINAL_COPY_LIMIT ? "history" : "copy";
}
