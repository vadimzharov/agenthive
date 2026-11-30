import React from "react";

export function CapabilitySecurityNotes() {
  return React.createElement(
    "div",
    {
      className: "mb-4 rounded-md border border-amber-500/40 bg-amber-500/[0.06] px-3 py-2.5 text-xs leading-relaxed text-muted-foreground",
      "aria-label": "Capability security notes",
    },
    React.createElement("p", { className: "mb-1 font-semibold text-foreground" }, "Security notes"),
    React.createElement(
      "ul",
      { className: "list-disc space-y-1 pl-4" },
      React.createElement("li", null, "Browser (Chromium) runs with its sandbox disabled to work in an unprivileged container."),
      React.createElement("li", null, "Docker build's in-cluster registry is unauthenticated; isolation depends on network policies."),
      React.createElement("li", null, "The agent's sandbox namespace has no separate authentication; access is scoped to that namespace."),
    ),
  );
}
