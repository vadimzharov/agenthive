export function cleanSubpath(value) {
  const raw = String(value || "").trim();
  if (!raw) return "";
  if (raw.length > 200 || raw.startsWith("/")) throw new Error("Use a relative folder path up to 200 characters.");
  const parts = raw.split("/").filter((part) => part && part !== ".");
  if (parts.length > 10 || parts.some((part) => part === ".." || part.startsWith(".git"))) throw new Error("That folder path is not allowed.");
  return parts.join("/");
}

export function previewUploadPath(dest, subpath, name = "<file>", configPath = "") {
  const roots = { uploads: "/uploads", workspace: "/workspace", tmp: "/tmp", config: configPath };
  return `${roots[dest] || "/uploads"}${subpath ? `/${subpath}` : ""}${dest === "uploads" ? "/<generated-name>" : `/${name}`}`;
}

export function quoteTerminalPath(value) {
  return /^[A-Za-z0-9._/-]+$/.test(value) ? value : `'${String(value).replaceAll("'", "'\\''")}'`;
}
