import { repoDirName } from "./repos.js";

// Where each selected repo will land -- mirrors the server's planClone:
// one repo goes to /workspace unless intoSubdir; two or more always get
// /workspace/<name>.
export function clonePaths(repos, intoSubdir) {
  const subdirs = repos.length > 1 || intoSubdir;
  return repos.map((r) => (subdirs ? `/workspace/${repoDirName(r.url)}` : "/workspace"));
}

// Folder names two or more repositories would both clone into (only
// matters with two or more, when each gets its own folder).
export function cloneClashes(repos) {
  if (repos.length < 2) return [];
  const seen = new Set();
  const out = new Set();
  repos.forEach((r) => {
    const dir = repoDirName(r.url);
    if (seen.has(dir)) out.add(dir);
    seen.add(dir);
  });
  return [...out];
}
