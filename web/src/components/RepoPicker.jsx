import React, { useMemo, useState } from "react";
import { X, Plus, AlertTriangle } from "lucide-react";
import { Input } from "./ui/input";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Hint } from "./ui/label";
import { normalizeRepoUrl, repoDirName, validateSSHRepoUrl } from "../lib/repos";

// Where each selected repo will land -- mirrors the server's planClone:
// one repo goes to /workspace unless intoSubdir; two or more always get
// /workspace/<name>.
export function clonePaths(repos, intoSubdir) {
  const subdirs = repos.length > 1 || intoSubdir;
  return repos.map((r) => (subdirs ? `/workspace/${repoDirName(r.url)}` : "/workspace"));
}

// Multi-repo "select or type" picker for the New Instance dialog's
// Repository tab (issue #22). `value` is [{ key, url, ref, savedId? }].
export function RepoPicker({ savedRepos, value, onChange, cloneIntoSubdir, onCloneIntoSubdirChange, hasSshCredential }) {
  const [typed, setTyped] = useState("");
  const [typedError, setTypedError] = useState("");

  const selectedKeys = useMemo(() => new Set(value.map((r) => normalizeRepoUrl(r.url))), [value]);
  const paths = clonePaths(value, cloneIntoSubdir);

  const clashes = useMemo(() => {
    if (value.length < 2) return [];
    const seen = {};
    const out = new Set();
    value.forEach((r) => {
      const d = repoDirName(r.url);
      if (seen[d]) out.add(d);
      seen[d] = true;
    });
    return [...out];
  }, [value]);

  function toggleSaved(repo, checked) {
    const key = normalizeRepoUrl(repo.url);
    if (checked) {
      if (selectedKeys.has(key)) return;
      onChange([...value, { key: `saved:${repo.id}`, url: repo.url, ref: repo.defaultRef || "", savedId: repo.id }]);
    } else {
      onChange(value.filter((r) => normalizeRepoUrl(r.url) !== key));
    }
  }

  function addTyped() {
    const url = typed.trim();
    const err = validateSSHRepoUrl(url);
    if (err) {
      setTypedError(err);
      return;
    }
    const key = normalizeRepoUrl(url);
    if (selectedKeys.has(key)) {
      setTypedError("That repository is already selected.");
      return;
    }
    const saved = savedRepos.find((s) => normalizeRepoUrl(s.url) === key);
    onChange([
      ...value,
      saved
        ? { key: `saved:${saved.id}`, url: saved.url, ref: saved.defaultRef || "", savedId: saved.id }
        : { key: `typed:${key}`, url, ref: "" },
    ]);
    setTyped("");
    setTypedError("");
  }

  function setRef(key, ref) {
    onChange(value.map((r) => (r.key === key ? { ...r, ref } : r)));
  }

  function remove(key) {
    onChange(value.filter((r) => r.key !== key));
  }

  return (
    <div className="text-sm">
      <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">Saved repositories</p>
      {savedRepos.length === 0 ? (
        <Hint>None saved yet -- add some on the Repositories page, or type an SSH URL below.</Hint>
      ) : (
        <div className="rounded-md border border-border p-2 max-h-40 overflow-y-auto space-y-1.5 mb-3">
          {savedRepos.map((r) => (
            <label key={r.id} className="flex items-center gap-2 min-w-0">
              <Checkbox
                checked={selectedKeys.has(normalizeRepoUrl(r.url))}
                onCheckedChange={(v) => toggleSaved(r, v === true)}
              />
              <span className="font-medium shrink-0">{r.displayName}</span>
              {r.shared && <span className="text-[10px] uppercase tracking-wide text-accent shrink-0">Shared</span>}
              <span className="font-mono text-xs text-muted-foreground truncate">{r.url}</span>
            </label>
          ))}
        </div>
      )}

      <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mt-4 mb-2">Add an SSH URL</p>
      <div className="flex gap-2">
        <Input
          list="agenthive-saved-repo-urls"
          placeholder="git@github.com:org/repo.git"
          value={typed}
          onChange={(e) => {
            setTyped(e.target.value);
            setTypedError("");
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              addTyped();
            }
          }}
        />
        <datalist id="agenthive-saved-repo-urls">
          {savedRepos
            .filter((r) => !selectedKeys.has(normalizeRepoUrl(r.url)))
            .map((r) => (
              <option key={r.id} value={r.url}>
                {r.displayName}
              </option>
            ))}
        </datalist>
        <Button type="button" variant="secondary" onClick={addTyped} disabled={!typed.trim()}>
          <Plus className="h-4 w-4" /> Add
        </Button>
      </div>
      {typedError && <p className="text-xs text-destructive mt-1.5">{typedError}</p>}
      <p className="text-xs text-muted-foreground mt-1.5">
        Typed URLs are used for this instance only -- they aren't added to the Repositories list.
      </p>

      {value.length > 0 && (
        <>
          <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mt-5 mb-2">
            Will clone ({value.length})
          </p>
          <div className="space-y-2">
            {value.map((r, i) => (
              <div key={r.key} className="rounded-md border border-border p-2.5">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="font-medium">{repoDirName(r.url)}</div>
                    <div className="font-mono text-xs text-muted-foreground break-all">{r.url}</div>
                  </div>
                  <button
                    type="button"
                    aria-label={`Remove ${r.url}`}
                    className="text-muted-foreground hover:text-foreground shrink-0"
                    onClick={() => remove(r.key)}
                  >
                    <X className="h-4 w-4" />
                  </button>
                </div>
                <div className="flex items-center gap-2 mt-2">
                  <Input
                    className="h-8 max-w-[14rem]"
                    placeholder="branch/tag (default branch)"
                    aria-label={`Branch or tag for ${r.url}`}
                    value={r.ref}
                    onChange={(e) => setRef(r.key, e.target.value)}
                  />
                  <span className="text-xs text-muted-foreground">
                    → <code>{paths[i]}</code>
                  </span>
                </div>
              </div>
            ))}
          </div>

          {value.length === 1 ? (
            <>
              <label className="flex items-center gap-2 mt-4">
                <Checkbox checked={cloneIntoSubdir} onCheckedChange={(v) => onCloneIntoSubdirChange(v === true)} />
                Clone into a subdirectory (<code>/workspace/{repoDirName(value[0].url)}</code>)
              </label>
              <p className="text-xs text-muted-foreground mt-1.5">
                Off: the repo's contents go directly into <code>/workspace</code> (the agent starts inside the
                repo). On: it lands in its own folder, leaving room for other files next to it.
              </p>
            </>
          ) : (
            <p className="text-xs text-muted-foreground mt-3">
              With more than one repository, each is cloned into its own subdirectory, named the way{" "}
              <code>git clone</code> names it: {paths.map((p) => <code key={p} className="mr-1.5">{p}</code>)}
            </p>
          )}

          {clashes.length > 0 && (
            <p className="text-xs text-destructive mt-2">
              Two selected repositories would both clone into{" "}
              {clashes.map((d) => (
                <code key={d}>/workspace/{d}</code>
              ))}{" "}
              -- keep only one of them.
            </p>
          )}

          <p className="text-xs text-muted-foreground mt-3">
            One SSH credential (Secrets tab) is used for <em>every</em> repository here, so its key must have
            access to all of them.
          </p>
          {!hasSshCredential && (
            <p className="flex items-center gap-1.5 text-xs text-destructive mt-1.5">
              <AlertTriangle className="h-3.5 w-3.5 shrink-0" /> No SSH credential attached yet -- pick one on the
              Secrets tab, or Create will be rejected.
            </p>
          )}
        </>
      )}
    </div>
  );
}
