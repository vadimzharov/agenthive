import React, { useState, useMemo } from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { normalizeRepoUrl, repoDirName, validateSSHRepoUrl } from "../../lib/repos";

export function RepoPickerDialog({ open, onOpenChange, savedRepos = [], selectedRepos = [], onAdd }) {
  const [query, setQuery] = useState("");
  const [cat, setCat] = useState("All");
  const [typed, setTyped] = useState("");
  const [typedError, setTypedError] = useState("");
  const [added, setAdded] = useState([]);

  const selectedKeys = useMemo(() => new Set(selectedRepos.map((r) => normalizeRepoUrl(r.url))), [selectedRepos]);

  const filtered = useMemo(() => {
    const q = query.toLowerCase();
    return savedRepos.filter((r) => {
      const text = `${r.displayName} ${r.url}`.toLowerCase();
      return (!q || text.includes(q)) && (cat === "All" || (cat === "Shared" && r.shared) || (cat === "Mine" && !r.shared));
    });
  }, [savedRepos, query, cat]);

  const counts = useMemo(() => ({
    All: savedRepos.length,
    Mine: savedRepos.filter((r) => !r.shared).length,
    Shared: savedRepos.filter((r) => r.shared).length,
  }), [savedRepos]);

  function handleAddSaved(repo) {
    if (selectedKeys.has(normalizeRepoUrl(repo.url))) return;
    onAdd({ key: `saved:${repo.id}`, url: repo.url, ref: repo.defaultRef || "", savedId: repo.id });
    setAdded((prev) => [...prev, repo.displayName]);
  }

  function handleAddTyped() {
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
    onAdd(saved
      ? { key: `saved:${saved.id}`, url: saved.url, ref: saved.defaultRef || "", savedId: saved.id }
      : { key: `typed:${key}`, url, ref: "" }
    );
    setAdded((prev) => [...prev, url]);
    setTyped("");
    setTypedError("");
  }

  function handleClose() {
    setQuery("");
    setCat("All");
    setTyped("");
    setTypedError("");
    setAdded([]);
    onOpenChange(false);
  }

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent size="lg">
        <DialogHeader title="Add repositories" />
        <DialogBody className="space-y-4">
          <Input
            placeholder="Search saved repositories…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <div className="flex flex-wrap gap-2">
            {["All", "Mine", "Shared"].map((f) => (
              <button
                key={f}
                type="button"
                className={`rounded-full border px-3 py-1 text-xs transition-colors ${cat === f ? "border-accent bg-accent/10 text-accent" : "border-border text-muted-foreground hover:text-foreground"}`}
                onClick={() => setCat(f)}
              >
                {f} <span className="ml-1 opacity-60">{counts[f]}</span>
              </button>
            ))}
          </div>
          {added.length > 0 && (
            <p className="text-xs text-emerald-400">Added: {added.join(", ")}</p>
          )}
          <div className="rounded-md border border-border overflow-hidden max-h-[250px] overflow-y-auto divide-y divide-border">
            {filtered.length === 0 ? (
              <p className="px-4 py-6 text-sm text-muted-foreground">No saved repositories match.</p>
            ) : (
              filtered.map((r) => {
                const isSelected = selectedKeys.has(normalizeRepoUrl(r.url));
                return (
                  <button
                    key={r.id}
                    type="button"
                    className={`flex w-full items-center gap-3 p-3 text-left transition-colors hover:bg-muted/40 ${isSelected ? "opacity-50" : ""}`}
                    disabled={isSelected}
                    onClick={() => handleAddSaved(r)}
                  >
                    <span
                      className="flex h-8 w-7 shrink-0 items-center justify-center bg-muted text-[9px] font-bold text-muted-foreground"
                      style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}
                    >
                      GIT
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="font-semibold text-sm">{r.displayName}</span>
                        {r.shared && <span className="rounded-full border border-border px-2 py-0.5 text-[10px] text-muted-foreground">shared · {r.owner}</span>}
                      </div>
                      <p className="text-xs text-muted-foreground font-mono truncate">{r.url}</p>
                    </div>
                    {isSelected ? (
                      <span className="text-xs text-muted-foreground shrink-0">Added</span>
                    ) : (
                      <Button type="button" variant="secondary" size="sm" className="shrink-0">Add</Button>
                    )}
                  </button>
                );
              })
            )}
          </div>

          <div className="rounded-md border border-border p-3 bg-muted/30">
            <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground mb-2">Add by SSH URL</p>
            <div className="flex gap-2">
              <Input
                placeholder="git@github.com:org/repo.git"
                value={typed}
                onChange={(e) => { setTyped(e.target.value); setTypedError(""); }}
                onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); handleAddTyped(); } }}
              />
              <Button type="button" variant="secondary" onClick={handleAddTyped} disabled={!typed.trim()}>Add</Button>
            </div>
            {typedError && <p className="text-xs text-destructive mt-1.5">{typedError}</p>}
            <p className="text-xs text-muted-foreground mt-1.5">Used for this agent only; not saved to the Repositories page.</p>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="button" onClick={handleClose}>
            {added.length > 0 ? "Done" : "Close"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
