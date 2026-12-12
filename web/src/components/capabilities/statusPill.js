// Pure helper: choose status pill label and classes from definitionStatus.
// Priority: Invalid > Newer built-in > Edited > Not in use > Valid.
export function statusPillInfo(defStatus, inUse, count) {
	if (defStatus && Object.hasOwn(defStatus, "edited")) {
		if (defStatus.newerBuiltInAvailable) return { label: "Newer built-in", className: "border-amber-500/40 text-amber-400" };
		if (defStatus.edited) return { label: "Edited", className: "border-sky-500/40 text-sky-400" };
		return statusPillInfo(null, inUse, count);
	}
  if (defStatus && !defStatus.valid) return { label: "Invalid", className: "border-destructive/40 text-destructive" };
  if (defStatus && defStatus.newerBuiltInAvailable) return { label: "Newer built-in", className: "border-amber-500/40 text-amber-400" };
  if (defStatus && defStatus.modified) return { label: "Edited", className: "border-sky-500/40 text-sky-400" };
  if (!inUse && count === 0) return { label: "Not in use", className: "border-muted-foreground/30 text-muted-foreground" };
  return { label: "Valid", className: "border-emerald-500/30 text-emerald-400" };
}
