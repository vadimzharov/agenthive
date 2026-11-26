import React, { useState, useMemo } from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { Button } from "../ui/button";
import { Input } from "../ui/input";

function MiniHex({ label, className = "" }) {
  return (
    <span
      className={`flex h-9 w-8 shrink-0 items-center justify-center bg-accent text-[9px] font-bold text-accent-foreground ${className}`}
      style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}
    >
      {label || "CAP"}
    </span>
  );
}

function Chip({ children, className = "" }) {
  return <span className={`inline-flex rounded-full border border-border px-2 py-0.5 text-[10px] font-medium capitalize text-muted-foreground ${className}`}>{children}</span>;
}

export function AddedPicker({
  open,
  onOpenChange,
  title,
  items = [],
  categories = [],
  onAdd,
  searchPlaceholder = "Search…",
  renderRow,
  itemText,
  emptyText = "No matches.",
}) {
  const [query, setQuery] = useState("");
  const [cat, setCat] = useState("All");
  const [added, setAdded] = useState([]);

  const filtered = useMemo(() => {
    const q = query.toLowerCase();
    return items.filter((item) => {
      const text = itemText ? itemText(item) : `${item.name} ${item.id} ${item.summary || ""} ${item.category || ""}`.toLowerCase();
      return (!q || text.includes(q)) && (cat === "All" || item.category === cat);
    });
  }, [items, query, cat, itemText]);

  const available = filtered.filter((item) => item.available !== false);
  const unavailable = filtered.filter((item) => item.available === false);

  function handleAdd(item) {
    onAdd(item);
    setAdded((prev) => [...prev, item.name || item.displayName]);
  }

  function handleClose() {
    setQuery("");
    setCat("All");
    setAdded([]);
    onOpenChange(false);
  }

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent size="lg">
        <DialogHeader title={title} />
        <DialogBody className="space-y-4">
          <Input
            placeholder={searchPlaceholder}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          {categories.length > 0 && (
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                className={`rounded-full border px-3 py-1 text-xs transition-colors ${cat === "All" ? "border-accent bg-accent/10 text-accent" : "border-border text-muted-foreground hover:text-foreground"}`}
                onClick={() => setCat("All")}
              >
                All <span className="ml-1 opacity-60">{items.length}</span>
              </button>
              {categories.map((c) => {
                const count = items.filter((i) => i.category === c).length;
                if (count === 0) return null;
                return (
                  <button
                    key={c}
                    type="button"
                    className={`rounded-full border px-3 py-1 text-xs transition-colors ${cat === c ? "border-accent bg-accent/10 text-accent" : "border-border text-muted-foreground hover:text-foreground"}`}
                    onClick={() => setCat(c)}
                  >
                    {c} <span className="ml-1 opacity-60">{count}</span>
                  </button>
                );
              })}
            </div>
          )}
          {added.length > 0 && (
            <p className="text-xs text-emerald-400">
              Added: {added.join(", ")}
            </p>
          )}
          <div className="rounded-md border border-border overflow-hidden max-h-[300px] overflow-y-auto">
            {available.length === 0 && unavailable.length === 0 ? (
              <p className="px-4 py-6 text-sm text-muted-foreground">{emptyText}</p>
            ) : (
              <>
                {available.map((item, i) =>
                  renderRow ? (
                    renderRow(item, { onAdd: () => handleAdd(item) })
                  ) : (
                    <button
                      key={item.id || i}
                      type="button"
                      className="flex w-full items-center gap-3 px-4 py-3 text-left border-t border-border transition-colors hover:bg-muted/40"
                      onClick={() => handleAdd(item)}
                    >
                      <MiniHex label={item.hiveLabel || item.abbr} />
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <span className="font-semibold text-sm">{item.displayName || item.name}</span>
                          {item.tier && <Chip>{item.tier}</Chip>}
                          {item.source && <Chip>{item.source}</Chip>}
                        </div>
                        <p className="text-xs text-muted-foreground mt-0.5">{item.summary || item.description}</p>
                      </div>
                      {/* The whole row is the button; this only looks like one. */}
                      <span aria-hidden="true" className="inline-flex h-8 items-center rounded-md bg-secondary px-3 text-xs font-medium text-secondary-foreground">Add</span>
                    </button>
                  )
                )}
                {unavailable.length > 0 && (
                  <div className="border-t border-border">
                    <p className="px-4 py-2 text-xs font-semibold text-muted-foreground">Unavailable</p>
                    {unavailable.map((item, i) => (
                      <div key={item.id || `unavail-${i}`} className="flex items-center gap-3 px-4 py-2 border-t border-border text-muted-foreground">
                        <MiniHex label={item.hiveLabel || item.abbr} className="opacity-50" />
                        <div className="min-w-0 flex-1">
                          <span className="text-xs font-medium">{item.displayName || item.name}</span>
                          <p className="text-xs text-amber-400 mt-0.5">{item.unavailableReason || "Unavailable"}</p>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </>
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
