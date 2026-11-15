// Client-side mirror of internal/instances/repos.go's SSH-only URL rules
// (issue #22). The server is authoritative -- this only gives instant
// feedback; the dialog's precheck and the Repositories API re-validate.

const SCP_LIKE = /^[A-Za-z0-9._~-]+@[A-Za-z0-9.-]+:\S+$/;

export const SSH_URL_HINT =
  "Only SSH URLs are supported (git@host:org/repo.git or ssh://[user@]host[:port]/path). HTTPS/HTTP clones would need credentials AgentHive doesn't support -- attach an SSH credential with access to the repo instead.";

// Returns an error message, or "" if url is an acceptable SSH clone URL.
export function validateSSHRepoUrl(raw) {
  const u = (raw || "").trim();
  if (!u) return "Repository URL is required.";
  if (/\s/.test(u)) return "Repository URL must not contain whitespace.";
  if (u.startsWith("-")) return "Repository URL must not start with '-'.";
  const i = u.indexOf("://");
  if (i >= 0) {
    if (u.slice(0, i).toLowerCase() !== "ssh") return SSH_URL_HINT;
    const rest = u.slice(i + 3);
    const slash = rest.indexOf("/");
    const host = slash >= 0 ? rest.slice(0, slash) : rest;
    const path = slash >= 0 ? rest.slice(slash) : "";
    if (!host.replace(/^.*@/, "").replace(/:\d*$/, "")) return "Repository URL is missing a host.";
    if (!path.replace(/\//g, "")) return "Repository URL is missing a repository path.";
    return "";
  }
  return SCP_LIKE.test(u) ? "" : SSH_URL_HINT;
}

function repoPath(u) {
  const i = u.indexOf("://");
  if (i >= 0) {
    const rest = u.slice(i + 3);
    const slash = rest.indexOf("/");
    return slash >= 0 ? rest.slice(slash) : "";
  }
  const c = u.indexOf(":");
  return c >= 0 ? u.slice(c + 1) : u;
}

// The directory plain `git clone <url>` would create.
export function repoDirName(url) {
  let p = repoPath((url || "").trim()).replace(/\/+$/, "");
  const i = p.lastIndexOf("/");
  if (i >= 0) p = p.slice(i + 1);
  return p.replace(/\.git$/, "");
}

export function normalizeRepoUrl(url) {
  return (url || "").trim().replace(/\/+$/, "").replace(/\.git$/, "");
}
