import React from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { Button } from "../ui/button";

function MiniHex({ label, className = "" }) {
  return (
    <span
      className={`flex h-10 w-9 shrink-0 items-center justify-center bg-accent text-[9px] font-bold text-accent-foreground ${className}`}
      style={{ clipPath: "polygon(50% 0%, 100% 25%, 100% 75%, 50% 100%, 0% 75%, 0% 25%)" }}
    >
      {label || "CAP"}
    </span>
  );
}

function Chip({ children }) {
  return <span className="inline-flex rounded-full border border-border px-2 py-0.5 text-[10px] font-medium capitalize text-muted-foreground">{children}</span>;
}

function KVRow({ label, children }) {
  return (
    <div className="flex gap-3 text-sm">
      <span className="w-40 shrink-0 font-medium text-muted-foreground">{label}</span>
      <span className="min-w-0">{children}</span>
    </div>
  );
}

export function CapabilityView({ open, onOpenChange, capability, onAdd }) {
  if (!capability) return null;

  const c = capability;
  const isAdded = onAdd !== undefined;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg">
        <DialogHeader title={c.displayName || c.name} />
        <DialogBody className="space-y-4">
          <div className="flex items-start gap-3">
            <MiniHex label={c.hiveLabel || c.abbr} />
            <div>
              <div className="flex items-center gap-2">
                <span className="text-sm text-muted-foreground">{c.category}</span>
                {c.tier && <Chip>{c.tier}</Chip>}
                {c.source && <Chip>{c.source}</Chip>}
              </div>
              <p className="mt-1 text-sm">{c.summary || c.description}</p>
            </div>
          </div>

          <div className="space-y-2 pt-2 border-t border-border">
            <KVRow label="Adds to the pod">
              {c.addsToPod || "sidecar"}
            </KVRow>
            <KVRow label="Requires">
              {[c.requires?.toolbox && "the toolbox", c.requires?.adminOnly && "an admin to add it", c.requires?.envCredentialKeys?.length > 0 && `env credential keys: ${c.requires.envCredentialKeys.join(", ")}`].filter(Boolean).join(", ") || "nothing special"}
            </KVRow>
            <KVRow label="Works with">
              {(c.compatibility?.agentTypes || []).length > 0
                ? (c.compatibility.agentTypes.includes("*") ? "all agents" : c.compatibility.agentTypes.join(", "))
                : "all agents"}
              {" · "}
              {(c.compatibility?.modes || []).length > 0
                ? (c.compatibility.modes || []).join(", ") + " mode"
                : "persistent and task mode"}
            </KVRow>
            {c.podSecurity && (
              <KVRow label="Pod security">
                <Chip>{c.podSecurity}</Chip>
              </KVRow>
            )}
            {c.settings?.length > 0 && (
              <KVRow label="Per-agent settings">
                {c.settings.map((s) => s.label || s.key).join(", ")}
              </KVRow>
            )}
            {c.skill && (
              <KVRow label="Skill">
                <span className="text-sm">{typeof c.skill === "string" ? c.skill : c.skill.name}</span>
              </KVRow>
            )}
            {c.docs && (
              <KVRow label="Docs">
                <a href={c.docs} target="_blank" rel="noopener noreferrer" className="text-accent hover:underline text-sm">
                  {c.docs}
                </a>
              </KVRow>
            )}
          </div>
        </DialogBody>
        <DialogFooter>
          <Button variant="secondary" onClick={() => onOpenChange(false)}>Close</Button>
          {isAdded ? (
            <span className="text-xs text-muted-foreground flex items-center gap-1">
              <span className="inline-block h-3 w-3 rounded-full bg-emerald-400" /> Already added
            </span>
          ) : (
            <Button onClick={() => { onAdd(); onOpenChange(false); }}>Add</Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
