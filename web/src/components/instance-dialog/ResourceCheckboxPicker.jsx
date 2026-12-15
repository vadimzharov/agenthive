import React, { useMemo, useState } from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { canSelectPickerItem, filterPickerItems, selectedPickerNames } from "./resourcePicker.js";

export function ResourceCheckboxPicker({
  open, onOpenChange, title, items = [], selectedIds = [], onToggle,
  getId = (item) => item.id, getName = (item) => item.name,
  getSearchText = (item) => `${item.name || ""} ${item.description || ""}`,
  getCategory = (item) => item.category || "",
  categories = ["All", "Mine", "Shared"], renderDetails, searchPlaceholder = "Search…",
  limit, limitLabel,
}) {
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState("All");
  const filtered = useMemo(() => filterPickerItems(items, query, category, getSearchText, getCategory), [items, query, category, getSearchText, getCategory]);
  const added = selectedPickerNames(items, selectedIds, getId, getName);
  const counts = useMemo(() => Object.fromEntries(categories.map((name) => [name, filterPickerItems(items, "", name, getSearchText, getCategory).length])), [items, categories, getSearchText, getCategory]);

  function close() {
    setQuery("");
    setCategory("All");
    onOpenChange(false);
  }

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent size="lg">
        <DialogHeader title={title} />
        <DialogBody className="space-y-4">
          <Input placeholder={searchPlaceholder} value={query} onChange={(event) => setQuery(event.target.value)} />
          <div className="flex flex-wrap gap-2">
            {categories.map((name) => (
              <button key={name} type="button" className={`rounded-full border px-3 py-1 text-xs transition-colors ${category === name ? "border-accent bg-accent/10 text-accent" : "border-border text-muted-foreground hover:text-foreground"}`} onClick={() => setCategory(name)}>
                {name} <span className="ml-1 opacity-60">{counts[name]}</span>
              </button>
            ))}
          </div>
          {limitLabel && <p className="text-xs text-muted-foreground">{limitLabel}</p>}
          {added.length > 0 && <p className="text-xs text-emerald-400">Added: {added.join(", ")}</p>}
          <div className="rounded-md border border-border overflow-hidden max-h-[300px] overflow-y-auto divide-y divide-border">
            {filtered.length === 0 ? <p className="px-4 py-6 text-sm text-muted-foreground">No matches.</p> : filtered.map((item) => {
              const id = getId(item);
              const checked = selectedIds.includes(id);
              const canSelect = canSelectPickerItem(selectedIds, id, limit);
              return <label key={id} className={`flex w-full items-center gap-3 p-4 text-left transition-colors ${canSelect ? "cursor-pointer hover:bg-muted/40" : "cursor-not-allowed opacity-50"}`}>
                <input type="checkbox" checked={checked} disabled={!canSelect} onChange={() => onToggle(item)} className="accent-accent" />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2"><span className="font-semibold text-sm">{getName(item)}</span>{item.hive && <span className="rounded-full border border-accent/50 px-2 py-0.5 text-[10px] text-accent">on Hive</span>}{item.shared && <span className="rounded-full border border-border px-2 py-0.5 text-[10px] text-muted-foreground">shared · {item.owner}</span>}</div>
                  {renderDetails ? renderDetails(item) : <>
                    {item.fileName && <p className="mt-0.5 truncate text-xs text-muted-foreground font-mono">{item.fileName}</p>}
                    {item.envVar && <p className="mt-0.5 truncate text-xs text-muted-foreground font-mono">{item.envVar}</p>}
                    {item.envKeys?.length > 0 && <p className="mt-0.5 truncate text-xs text-muted-foreground font-mono">{item.envKeys.join(" ")}</p>}
                    {item.description && <p className="mt-0.5 truncate text-xs text-muted-foreground" title={item.description}>{item.description}</p>}
                  </>}
                </div>
              </label>;
            })}
          </div>
        </DialogBody>
        <DialogFooter><Button type="button" onClick={close}>{added.length > 0 ? "Done" : "Close"}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
