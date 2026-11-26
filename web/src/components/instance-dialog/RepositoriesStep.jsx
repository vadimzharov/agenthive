import React, { useMemo } from "react";
import { Plus, TriangleAlert, ArrowRight } from "lucide-react";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { HintButton } from "./HintButton";
import { Pill } from "./DialogStepper";
import { normalizeRepoUrl, repoDirName } from "../../lib/repos";
import { clonePaths, cloneClashes } from "../../lib/clonePaths.js";

const HEX_CLIP = "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)";

function GitHex() {
  return (
    <span className="flex h-[39px] w-[34px] shrink-0 items-center justify-center bg-muted text-[9px] font-extrabold text-muted-foreground" style={{ clipPath: HEX_CLIP }}>
      GIT
    </span>
  );
}

// The Repositories step (mockup 20-repositories.png): "Added · n", one
// row per repository with its branch and the folder it lands in, then
// what /workspace looks like inside the agent. Add repository opens
// RepoPickerDialog (saved repositories and a typed SSH URL).
export function RepositoriesStep({
  repos,
  onChange,
  savedRepos = [],
  cloneIntoSubdir,
  onCloneIntoSubdirChange,
  hasSshCredential,
  toolboxOff,
  onAdd,
  onGoToCredentials,
}) {
  const paths = clonePaths(repos, cloneIntoSubdir);
  const clashes = cloneClashes(repos);
  const savedByUrl = useMemo(() => {
    const map = new Map();
    savedRepos.forEach((r) => map.set(normalizeRepoUrl(r.url), r));
    return map;
  }, [savedRepos]);

  const setRef = (key, ref) => onChange(repos.map((r) => (r.key === key ? { ...r, ref } : r)));
  const remove = (key) => onChange(repos.filter((r) => r.key !== key));

  return (
    <div>
      <div className="mb-2.5 mt-1.5 flex items-center gap-2">
        <b className="text-[13px] font-semibold">Added · {repos.length}</b>
        <HintButton tip="repos" />
        <span className="text-[11.5px] text-muted-foreground">optional · needs the toolbox</span>
        {!toolboxOff && (
          <Button type="button" variant="secondary" size="sm" className="ml-auto" onClick={onAdd}>
            <Plus className="mr-1 h-3.5 w-3.5" /> Add repository
          </Button>
        )}
      </div>

      {toolboxOff && (
        <div className="mb-3 flex items-start gap-2 rounded-lg border border-amber-500/50 bg-amber-500/[0.08] px-2.5 py-2 text-xs text-amber-300">
          <TriangleAlert className="mt-px h-3.5 w-3.5 shrink-0" />
          <span>Cloning a repository needs git from the Toolbox, which is removed. Add the Toolbox back in Capabilities{repos.length > 0 ? ", or remove these repositories" : ""}.</span>
        </div>
      )}

      {repos.length === 0 && (
        <p className="mb-3 rounded-[10px] border border-dashed border-border px-4 py-5 text-center text-[13px] text-muted-foreground">
          No repositories: the workspace starts empty. <b className="font-semibold text-foreground">Add repository</b> picks a saved one or takes an SSH URL.
        </p>
      )}

      <div className="mb-2 flex flex-col gap-2">
        {repos.map((repo, i) => {
          const saved = savedByUrl.get(normalizeRepoUrl(repo.url));
          return (
            <div key={repo.key} className="rounded-[10px] border border-border bg-background px-2.5 py-2">
              <div className="flex items-center gap-2.5">
                <GitHex />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[13px] font-semibold">{saved?.displayName || repoDirName(repo.url)}</span>
                    {saved && <Pill>{saved.shared ? "shared" : "saved"}</Pill>}
                  </div>
                  <p className="truncate text-[11.5px] text-muted-foreground">{repo.url}</p>
                </div>
                <Button type="button" variant="secondary" size="sm" className="h-7 px-2.5 text-xs" aria-label={`Remove ${repo.url}`} onClick={() => remove(repo.key)}>
                  Remove
                </Button>
              </div>
              <div className="mt-1.5 flex flex-wrap items-center gap-2 pl-11 text-xs text-muted-foreground">
                <label htmlFor={`repo-ref-${repo.key}`}>Branch</label>
                {i === 0 && <HintButton tip="branch" />}
                <input
                  id={`repo-ref-${repo.key}`}
                  aria-label={`Branch or tag for ${repo.url}`}
                  placeholder="default branch"
                  value={repo.ref}
                  onChange={(e) => setRef(repo.key, e.target.value)}
                  className="w-[180px] rounded-[7px] border border-border bg-card px-2.5 py-1 text-[13px] text-foreground placeholder:text-muted-foreground/70"
                />
                <ArrowRight className="h-3 w-3" /> clones into
                <code className={clashes.includes(repoDirName(repo.url)) && repos.length > 1 ? "rounded bg-red-500/15 px-1.5 py-0.5 text-red-300" : "rounded bg-accent/10 px-1.5 py-0.5 text-accent"}>{paths[i]}</code>
              </div>
            </div>
          );
        })}
      </div>

      {repos.length === 1 && (
        <label className="mb-3 mt-1 flex items-center gap-2 text-xs">
          <Checkbox checked={cloneIntoSubdir} onCheckedChange={(v) => onCloneIntoSubdirChange(v === true)} />
          Clone into a subdirectory (<code>/workspace/{repoDirName(repos[0].url)}</code>) instead of straight into <code>/workspace</code>
        </label>
      )}

      {repos.length > 0 && (
        <div className="mb-2 mt-2 rounded-[10px] border border-dashed border-border px-3 py-2.5 text-xs">
          <div className="mb-1 text-[10.5px] font-semibold uppercase tracking-[0.06em] text-muted-foreground">Inside the agent</div>
          <div className="text-muted-foreground">/workspace/</div>
          {paths[0] === "/workspace" ? (
            <div className="grid grid-cols-[140px_1fr] gap-x-3 py-0.5 pl-4">
              <b className="font-semibold text-foreground">(contents)</b>
              <span className="text-muted-foreground">from {repos[0].url}{repos[0].ref ? ` · ${repos[0].ref}` : ""}</span>
            </div>
          ) : (
            repos.map((repo, i) => (
              <div key={repo.key} className="grid grid-cols-[140px_1fr] gap-x-3 py-0.5 pl-4">
                <b className="truncate font-semibold text-foreground">{paths[i].replace("/workspace/", "")}/</b>
                <span className="truncate text-muted-foreground">from {repo.url}{repo.ref ? ` · ${repo.ref}` : ""}</span>
              </div>
            ))
          )}
          <p className="mt-2 text-muted-foreground">
            {paths[0] === "/workspace" ? "The agent starts inside the repository." : "The agent starts in /workspace and sees each repository as a folder."}
          </p>
        </div>
      )}

      {repos.length > 1 && (
        <p className="mb-2 text-xs text-muted-foreground">
          With two or more repositories, each gets its own folder, named the way <code className="rounded bg-muted px-1">git clone</code> names it.
        </p>
      )}
      {clashes.length > 0 && (
        <p role="alert" className="mb-2 text-xs text-red-400">
          Two repositories would both clone into {clashes.map((d) => <code key={d} className="mr-1">/workspace/{d}</code>)}: keep only one of them.
        </p>
      )}
      {repos.length > 0 && !hasSshCredential && (
        <div className="mt-2 flex items-start gap-2 rounded-lg border border-amber-500/50 bg-amber-500/[0.08] px-2.5 py-2 text-xs text-amber-300">
          <TriangleAlert className="mt-px h-3.5 w-3.5 shrink-0" />
          <span>
            Repositories are cloned with the SSH deploy key, which needs read access to all of them.{" "}
            <button type="button" className="inline-flex items-center gap-1 text-accent hover:underline" onClick={onGoToCredentials}>Pick one in Credentials <ArrowRight className="h-3 w-3" /></button>
          </span>
        </div>
      )}
    </div>
  );
}
