export function helperDocsHref(value, origin = "") {
  if (typeof value !== "string") return "";
  let path = value;
  if (/^https?:\/\//i.test(path)) {
    try {
      const url = new URL(path);
      if (!origin || url.origin !== origin) return "";
      path = `${url.pathname}${url.search}${url.hash}`;
    } catch { return ""; }
  }
  if (!path.startsWith("/docs/") || path.startsWith("//") || /[\\\s<>"']/u.test(path)) return "";
  const pathname = path.split(/[?#]/, 1)[0];
  let decodedPath;
  try { decodedPath = decodeURIComponent(pathname); } catch { return ""; }
  if (decodedPath.split("/").some((part) => part === "." || part === "..")) return "";
  return path;
}

// Links, docs paths, code, bold and *italic* are at the odd positions, plain
// text at the even ones. A lone * (a glob, a multiplication) stays text.
const INLINE = /(\[[^\]]+\]\([^\s)]+\)|\/docs\/[A-Za-z0-9_/#?=&%-]+|`[^`]+`|\*\*[^*]+\*\*|(?<![\w*])\*(?=[^\s*.])[^*]*[^\s*]\*(?![\w*]))/g;

export function helperInlineParts(text) {
  return text.split(INLINE);
}
