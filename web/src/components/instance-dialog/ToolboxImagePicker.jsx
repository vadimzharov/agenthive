import React, { useState, useMemo } from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
function Chip({ children, className = "" }) {
  return <span className={`inline-flex rounded-full border px-2 py-0.5 text-[10px] font-medium text-muted-foreground ${className}`}>{children}</span>;
}

export function ToolboxImagePicker({ open, onOpenChange, images = [], currentId, onSelect }) {
  const [query, setQuery] = useState("");

  const filtered = useMemo(() => {
    const q = query.toLowerCase();
    return images.filter((img) => {
      const text = `${img.name} ${img.description || ""} ${img.repository}:${img.tag}`.toLowerCase();
      return !q || text.includes(q);
    });
  }, [images, query]);

  function handleClose() {
    setQuery("");
    onOpenChange(false);
  }

  function handleSelect(img) {
    onSelect(img);
    handleClose();
  }

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent size="lg">
        <DialogHeader title="Choose a toolbox image" />
        <DialogBody className="space-y-4">
          <Input
            placeholder="Search by name, description or image…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <div className="rounded-md border border-border overflow-hidden max-h-[350px] overflow-y-auto divide-y divide-border">
            {filtered.length === 0 ? (
              <p className="px-4 py-6 text-sm text-muted-foreground">No matches.</p>
            ) : (
              filtered.map((img) => {
                const isCurrent = img.name === currentId;
                return (
                  <button
                    key={img.name}
                    type="button"
                    className={`flex w-full items-start gap-3 p-4 text-left transition-colors hover:bg-muted/40 ${isCurrent ? "bg-accent/5" : ""}`}
                    onClick={() => handleSelect(img)}
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="font-semibold text-sm">{img.name}</span>
                        {img.isDefault && <Chip className="text-accent border-accent/50">default</Chip>}
                        {isCurrent && <Chip className="text-emerald-400 border-emerald-400/50">current</Chip>}
                      </div>
                      <p className="mt-0.5 text-xs text-muted-foreground">{img.description}</p>
                      {img.tools?.length > 0 && <p className="mt-1 text-xs text-muted-foreground">Includes: {img.tools.join(", ")}</p>}
                      <p className="mt-1 font-mono text-xs text-muted-foreground">{img.repository}:{img.tag}</p>
                    </div>
                    {isCurrent ? (
                      <span className="text-xs text-emerald-400 shrink-0">Selected</span>
                    ) : (
                      <Button type="button" variant="secondary" size="sm" className="shrink-0">Use</Button>
                    )}
                  </button>
                );
              })
            )}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button type="button" onClick={handleClose}>Close</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function ToolboxImageView({ open, onOpenChange, image }) {
  if (!image) return null;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="md">
        <DialogHeader
          title={image.name}
          description={`Toolbox image${image.isDefault ? " · the default" : ""}`}
        />
        <DialogBody className="space-y-3">
          <p className="text-sm text-muted-foreground">{image.description}</p>
          <div className="space-y-2 text-sm">
            <div className="flex gap-3">
              <span className="w-24 shrink-0 font-medium text-muted-foreground">Image</span>
              <code className="text-xs">{image.repository}:{image.tag}</code>
            </div>
            {Array.isArray(image.tools) ? image.tools.length > 0 && (
              <div className="flex gap-3">
                <span className="w-24 shrink-0 font-medium text-muted-foreground">Includes</span>
                <span className="text-muted-foreground">{image.tools.join(", ")}</span>
              </div>
            ) : image.tools && <div className="flex gap-3"><span className="w-24 shrink-0 font-medium text-muted-foreground">Includes</span><span className="text-muted-foreground">{image.tools}</span></div>}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button variant="secondary" onClick={() => onOpenChange(false)}>Close</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
