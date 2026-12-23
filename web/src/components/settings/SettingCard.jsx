import React, { createContext, useContext, useEffect } from "react";
import { Card } from "../ui/card";
import { Button } from "../ui/button";
import { cn } from "../../lib/utils";

// The Settings page's group and its unsaved-edits registry (#1195).
export const SettingsGroupContext = createContext({ group: "", registry: null });

// SettingCard: one setting, or a few that are saved together. A header with
// the title and a short help, optional badge for read-only status cards;
// rows (SettingRow) or a table; a footer with Cancel and Save only while the
// card has unsaved edits. `form` comes from useSettingForm.
export function SettingCard({ id, title, help, badge, headerRight, form, onSave, saveDisabled, children, className }) {
  const { group, registry } = useContext(SettingsGroupContext);
  const dirty = !!form?.dirty;
  useEffect(() => {
    registry?.set(id, group, dirty);
  }, [registry, id, group, dirty]);
  useEffect(() => () => registry?.set(id, group, false), [registry, id, group]);

  return (
    <Card data-setting-card={id} className={cn("overflow-hidden transition-colors", dirty && "border-amber-500/60", className)}>
      <div className="flex items-start justify-between gap-4 border-b border-border px-5 py-3.5">
        <div className="min-w-0">
          <h3 className="flex items-center gap-2 text-sm font-semibold text-foreground">{title}{badge}</h3>
          {help ? <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">{help}</p> : null}
        </div>
        <div className="flex shrink-0 items-center gap-3">
          {form?.saved && !dirty && <span role="status" className="text-xs text-emerald-400">Saved.</span>}
          {headerRight}
        </div>
      </div>
      {form?.loading ? <p className="px-5 py-4 text-sm text-muted-foreground">Loading…</p> : children}
      {form?.error && !dirty && <p role="alert" className="border-t border-border px-5 py-3 text-sm text-destructive">{form.error}</p>}
      {dirty && (
        <div className="flex items-center justify-end gap-3 border-t border-border bg-muted/40 px-5 py-3">
          {form.error && <span role="alert" className="mr-auto text-sm text-destructive">{form.error}</span>}
          {!form.error && <span className="mr-auto text-xs text-amber-400">Unsaved changes</span>}
          <Button variant="ghost" size="sm" onClick={form.cancel} disabled={form.saving}>Cancel</Button>
          <Button size="sm" onClick={onSave} disabled={form.saving || saveDisabled}>{form.saving ? "Saving…" : "Save"}</Button>
        </div>
      )}
    </Card>
  );
}

// SettingRow: label and short help on the left (about 320 px), the control
// on the right. Stacks on narrow screens.
export function SettingRow({ label, help, htmlFor, children, className }) {
  return (
    <div className={cn("grid gap-x-8 gap-y-2 border-t border-border px-5 py-4 first:border-t-0 md:grid-cols-[320px_minmax(0,1fr)]", className)}>
      <div className="min-w-0">
        {htmlFor ? <label htmlFor={htmlFor} className="text-sm font-medium text-foreground">{label}</label> : <div className="text-sm font-medium text-foreground">{label}</div>}
        {help ? <p className="mt-0.5 text-xs leading-relaxed text-muted-foreground">{help}</p> : null}
      </div>
      <div className="min-w-0 self-center">{children}</div>
    </div>
  );
}

// CardBody: padding for content that spans the card (tables, lists).
export function CardBody({ children, className }) {
  return <div className={cn("px-5 py-4", className)}>{children}</div>;
}

export function StatusBadge({ tone = "ok", children }) {
  const tones = { ok: "border-emerald-500/40 bg-emerald-500/10 text-emerald-300", warn: "border-amber-500/40 bg-amber-500/10 text-amber-300", off: "border-border bg-muted text-muted-foreground" };
  return <span className={cn("inline-flex h-5 items-center rounded-full border px-2 text-[11px] font-medium leading-none", tones[tone])}>{children}</span>;
}
