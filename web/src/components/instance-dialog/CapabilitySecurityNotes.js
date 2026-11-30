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
      React.createElement("li", null, "When the browser capability is enabled, Chromium runs with its sandbox disabled to work in an unprivileged container."),
      React.createElement("li", null, "When the registry capability is enabled, the optional bundled registry is an unauthenticated in-cluster push target; its isolation depends on network-policy enforcement."),
      React.createElement("li", null, "When the Kubernetes sandbox capability is enabled, the agent gets Kubernetes access scoped to its sandbox namespace. Other credentials and capabilities may provide additional access."),
    ),
  );
}
