import React, { useState, useMemo } from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { Button } from "../ui/button";
import { Input } from "../ui/input";

export function EnvSecretPicker({ open, onOpenChange, credentials = [], selectedIds = [], onToggle }) {
  const [query, setQuery] = useState("");
  const [cat, setCat] = useState("All");
  const [added, setAdded] = useState([]);

  const filtered = useMemo(() => {
    const q = query.toLowerCase();
    return credentials.filter((c) => {
      const text = `${c.name} ${(c.envKeys || []).join(" ")}`.toLowerCase();
      return (!q || text.includes(q)) && (cat === "All" || (cat === "Shared" && c.shared) || (cat === "Mine" && !c.shared));
    });
  }, [credentials, query, cat]);

  function handleToggle(cred) {
    onToggle(cred);
    setAdded((prev) => {
      if (prev.includes(cred.name)) return prev;
      return [...prev, cred.name];
    });
  }

  function handleClose() {
    setQuery("");
    setCat("All");
    setAdded([]);
    onOpenChange(false);
  }

  const counts = useMemo(() => ({
    All: credentials.length,
    Mine: credentials.filter((c) => !c.shared).length,
    Shared: credentials.filter((c) => c.shared).length,
  }), [credentials]);

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent size="lg">
        <DialogHeader title="Add environment secrets" />
        <DialogBody className="space-y-4">
          <Input
            placeholder="Search by name or variable…"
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
          <div className="rounded-md border border-border overflow-hidden max-h-[300px] overflow-y-auto divide-y divide-border">
            {filtered.length === 0 ? (
              <p className="px-4 py-6 text-sm text-muted-foreground">No matches.</p>
            ) : (
              filtered.map((c) => {
                const checked = selectedIds.includes(c.id);
                return (
                  <label
                    key={c.id}
                    className="flex w-full items-center gap-3 p-4 text-left transition-colors hover:bg-muted/40 cursor-pointer"
                  >
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => handleToggle(c)}
                      className="accent-accent"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="font-semibold text-sm">{c.name}</span>
                        {c.shared && <span className="rounded-full border border-border px-2 py-0.5 text-[10px] text-muted-foreground">shared · {c.owner}</span>}
                      </div>
                      <p className="mt-0.5 truncate text-xs text-muted-foreground font-mono">{(c.envKeys || []).join(" ")}</p>
                      {c.description && <p className="mt-0.5 truncate text-xs text-muted-foreground" title={c.description}>{c.description}</p>}
                    </div>
                  </label>
                );
              })
            )}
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

export function SkillPicker({ open, onOpenChange, skills = [], selectedNames = [], onToggle }) {
  const [query, setQuery] = useState("");
  const [cat, setCat] = useState("All");
  const [added, setAdded] = useState([]);

  const filtered = useMemo(() => {
    const q = query.toLowerCase();
    return skills.filter((s) => {
      const text = `${s.name} ${s.description || ""} ${s.owner || ""}`.toLowerCase();
      return (!q || text.includes(q)) && (cat === "All" || (cat === "Mine" && !s.shared) || (cat === "Shared" && s.shared) || (cat === "On Hive" && s.hive));
    });
  }, [skills, query, cat]);

  function handleToggle(skill) {
    onToggle(skill);
    setAdded((prev) => {
      if (prev.includes(skill.name)) return prev;
      return [...prev, skill.name];
    });
  }

  function handleClose() {
    setQuery("");
    setCat("All");
    setAdded([]);
    onOpenChange(false);
  }

  const counts = useMemo(() => ({
    All: skills.length,
    Mine: skills.filter((s) => !s.shared).length,
    Shared: skills.filter((s) => s.shared).length,
    "On Hive": skills.filter((s) => s.hive).length,
  }), [skills]);

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent size="lg">
        <DialogHeader title="Add skills" />
        <DialogBody className="space-y-4">
          <Input
            placeholder="Search skills…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <div className="flex flex-wrap gap-2">
            {["All", "Mine", "Shared", "On Hive"].map((f) => (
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
          <div className="rounded-md border border-border overflow-hidden max-h-[300px] overflow-y-auto divide-y divide-border">
            {filtered.length === 0 ? (
              <p className="px-4 py-6 text-sm text-muted-foreground">No matches.</p>
            ) : (
              filtered.map((s) => {
                const checked = selectedNames.includes(s.name);
                return (
                  <label
                    key={s.name}
                    className="flex w-full items-center gap-3 p-4 text-left transition-colors hover:bg-muted/40 cursor-pointer"
                  >
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => handleToggle(s)}
                      className="accent-accent"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="font-semibold text-sm">{s.name}</span>
                        {s.hive && <span className="rounded-full border border-accent/50 px-2 py-0.5 text-[10px] text-accent">on Hive</span>}
                        {s.shared && <span className="rounded-full border border-border px-2 py-0.5 text-[10px] text-muted-foreground">shared · {s.owner}</span>}
                      </div>
                      <p className="mt-0.5 text-xs text-muted-foreground">{s.description}</p>
                    </div>
                  </label>
                );
              })
            )}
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
