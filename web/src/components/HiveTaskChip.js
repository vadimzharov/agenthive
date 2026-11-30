import React from "react";
import { Loader2 } from "lucide-react";
import { taskChipText, taskChipCompactText } from "../lib/taskHelpers.js";

// The button provides native Enter/Space activation and remains disabled
// when the caller cannot navigate to the Tasks tab.
export function HiveTaskChip({ instance, context, onOpenAgentTab }) {
  const activeTask = instance.activeTask;
  const compactText = taskChipCompactText(activeTask);
  if (!compactText) return null;
  const fullText = taskChipText(activeTask);
  return React.createElement(
    "button",
    {
      type: "button",
      disabled: !onOpenAgentTab,
      title: `${context}\nActive task: ${fullText}`,
      "aria-label": `Open tasks for ${instance.spec.name}. ${fullText}`,
      className: "inline-flex max-w-[96px] items-center justify-center gap-1 whitespace-nowrap rounded-full bg-emerald-950 text-emerald-300 font-medium px-1.5 py-0.5 text-[9px] disabled:cursor-default hover:enabled:opacity-80",
      onClick: (e) => { e.stopPropagation(); onOpenAgentTab?.(instance, "tasks"); },
    },
    activeTask.status === "Running" ? React.createElement(Loader2, { className: "h-2.5 w-2.5 shrink-0 animate-spin" }) : null,
    React.createElement("span", null, compactText)
  );
}
