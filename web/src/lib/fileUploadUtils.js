export function cleanSubpath(value) {
  const raw = String(value || "").trim();
  if (!raw) return "";
  if (raw.length > 200 || raw.startsWith("/")) throw new Error("Use a relative folder path up to 200 characters.");
  const parts = raw.split("/").filter((part) => part && part !== ".");
  if (parts.length > 10 || parts.some((part) => part === ".." || part.startsWith(".git"))) throw new Error("That folder path is not allowed.");
  return parts.join("/");
}

export function uploadsDirectory(agentType) {
  return ({
    claude: "/home/claude/.cache/agenthive-uploads",
    codex: "/home/codex/.cache/agenthive-uploads",
    opencode: "/home/opencode/.local/share/opencode/agenthive-uploads",
  })[agentType] || "agent uploads directory";
}

export function previewUploadPath(dest, subpath, name = "<file>", configPath = "", uploadsPath = "agent uploads directory") {
  const roots = { uploads: uploadsPath, workspace: "/workspace", tmp: "/tmp", config: configPath };
  return `${roots[dest] || "/uploads"}${subpath ? `/${subpath}` : ""}${dest === "uploads" ? "/<generated-name>" : `/${name}`}`;
}

export function quoteTerminalPath(value) {
  return /^[A-Za-z0-9._/-]+$/.test(value) ? value : `'${String(value).replaceAll("'", "'\\''")}'`;
}
