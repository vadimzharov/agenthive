// Validation and helpers for keepHomeFolders.

const READY_MADE = [".config", ".local"];
const MAX_CUSTOM = 4;

// Validate a list of folder names (relative to home, like ".config", ".aws").
// Returns an array of error strings; empty means valid.
export function validateKeepHomeFolders(folders, atMaxCustom) {
  const errors = [];

  for (const folder of folders) {
    if (!folder) {
      errors.push("Folder name is required");
      continue;
    }
    // Must be relative
    if (folder.startsWith("/") || folder.startsWith("~")) {
      errors.push(`"${folder}" must be a relative path under the agent's home folder`);
      continue;
    }
    // No .. segments
    const segments = folder.split("/");
    if (segments.includes("..") || segments.includes(".")) {
      errors.push(`"${folder}" contains invalid segments`);
      continue;
    }
    // No empty segments
    if (segments.some((s) => s === "")) {
      errors.push(`"${folder}" contains empty segments`);
      continue;
    }
    // Reasonable length
    if (folder.length > 200) {
      errors.push(`"${folder}" is too long (max 200 characters)`);
      continue;
    }
  }

  // Check max count (only for non-ready-made entries)
  const customFolders = folders.filter((f) => !READY_MADE.includes(f));
  if (customFolders.length > MAX_CUSTOM) {
    errors.push(`At most ${MAX_CUSTOM} custom folders allowed (you have ${customFolders.length})`);
  }

  // Check duplicates
  const seen = new Set();
  for (const folder of folders) {
    if (seen.has(folder)) {
      errors.push(`"${folder}" is already in the list`);
    }
    seen.add(folder);
  }

  // Check overlaps: one entry inside another
  for (let i = 0; i < folders.length; i++) {
    for (let j = i + 1; j < folders.length; j++) {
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
