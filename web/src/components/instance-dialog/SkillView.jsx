import React from "react";
import { Dialog, DialogContent, DialogHeader, DialogFooter, DialogBody } from "../ui/dialog";
import { Button } from "../ui/button";
import { cn } from "../../lib/utils";
import { MarkdownContent } from "../ui/MarkdownContent";

function Chip({ children }) {
  return <span className="inline-flex rounded-full border border-border px-2 py-0.5 text-[10px] font-medium capitalize text-muted-foreground">{children}</span>;
}

export function SkillView({ open, onOpenChange, skill, capability }) {
  if (!skill) return null;

  const isCapabilitySkill = !!capability;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg">
        <DialogHeader
          title={skill.name}
          description={
            isCapabilitySkill
              ? `Built-in skill · comes with ${capability?.displayName || capability?.id} · read-only`
              : `${skill.shared ? "Shared by " + skill.owner : "Your skill"} · updated ${skill.updated || "unknown"}`
          }
        />
        <DialogBody>
          <div className="rounded-md border border-border overflow-hidden">
            <div className="flex items-center gap-2 border-b border-border bg-muted/50 px-3 py-2 text-xs text-muted-foreground">
              <span>SKILL.md</span>
              <span>·</span>
              <span>mounted read-only at <code>~/.agents/skills/{skill.name}/SKILL.md</code></span>
            </div>
            <div className={cn("max-h-[400px] overflow-y-auto p-4 text-xs leading-relaxed", skill.error ? "text-destructive" : "text-foreground")}>
              {skill.loading ? "Loading…" : skill.error ? skill.error : <MarkdownContent>{skill.body || skill.description || "(no content)"}</MarkdownContent>}
            </div>
          </div>
        </DialogBody>
        <DialogFooter>
          <Button variant="secondary" onClick={() => onOpenChange(false)}>Close</Button>
          {isCapabilitySkill ? (
            <Chip>Automatic</Chip>
          ) : (
            <span className="text-xs text-muted-foreground">View only</span>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
