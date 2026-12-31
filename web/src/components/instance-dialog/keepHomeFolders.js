// Validation and helpers for keepHomeFolders.

export const READY_MADE = [".config", ".local"];
export const MAX_CUSTOM = 4;

// Normalize a folder input to a relative name like ".config" or "work".
// Accepts ".foo", ".foo/", "~/.foo", "/home/<agent>/.foo", and "work".
// Returns { folder } or { error }.
export function normalizeKeepHomeFolder(input, home) {
  if (!home) home = "/home/<agent>";
  let normalized = input.trim();

  // Reject empty
  if (!normalized) {
    return { error: "Folder name is required" };
  }

  // Strip trailing slashes
  normalized = normalized.replace(/\/+$/, "");

  // Strip leading home path
  if (normalized === home) {
    return { error: "The home folder itself cannot be kept" };
  }
  if (normalized === "~") {
    return { error: "The home folder itself cannot be kept" };
  }
  if (normalized.startsWith(home + "/")) {
    normalized = normalized.slice(home.length + 1);
  } else if (normalized.startsWith("~/")) {
    normalized = normalized.slice(2);
  } else if (normalized.startsWith("/")) {
    return { error: `The folder must be inside the agent's home folder` };
  }

  // Reject .. and . segments
  const segments = normalized.split("/");
  if (segments.includes("..")) {
    return { error: `"${input}" can't contain ".."` };
  }
  if (segments.includes(".")) {
    return { error: `"${input}" contains invalid segments` };
  }

  // Reject empty segments
  if (segments.some((s) => s === "")) {
    return { error: `"${input}" contains empty segments` };
  }

  // Reasonable length
  if (normalized.length > 200) {
    return { error: `"${normalized}" is too long (max 200 characters)` };
  }

  return { folder: normalized };
}

// Validate a list of already-normalized folder names (relative to home, like ".config", ".aws").
// Returns an array of error strings; empty means valid.
export function validateKeepHomeFolders(folders) {
  const errors = [];

  // Check max count (only for non-ready-made entries)
  const customFolders = folders.filter((f) => !READY_MADE.includes(f));
  if (customFolders.length > MAX_CUSTOM) {
    errors.push(`At most ${MAX_CUSTOM} custom folders allowed (you have ${customFolders.length})`);
  }

  // Check duplicates (report once)
  const seen = new Set();
  for (const folder of folders) {
    if (seen.has(folder)) {
      errors.push(`"${folder}" is already in the list`);
    }
    seen.add(folder);
  }

  // Check overlaps: one entry inside another (skip if already reported as duplicate)
  for (let i = 0; i < folders.length; i++) {
    for (let j = i + 1; j < folders.length; j++) {
      if (folders[i] === folders[j]) continue; // duplicate, already reported
      const a = folders[i] + "/";
      const b = folders[j] + "/";
      if (a.startsWith(b) || b.startsWith(a)) {
        errors.push(`"${folders[i]}" and "${folders[j]}" overlap`);
      }
    }
  }

  return errors;
}

// Resolve a folder name to a full path for display.
export function keepHomeFolderResolvedPath(folder, home) {
  if (!home) home = "/home/<agent>";
  return home + "/" + folder;
}
