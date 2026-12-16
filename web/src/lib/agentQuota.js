export function quotaLabel(quota) {
  if (!quota || quota.limit == null) return "";
  return `${quota.used} / ${quota.limit} agents${quota.limit === 0 ? ": you can't create agents" : ""}`;
}

export function quotaLimitInput(value) {
  return value == null ? "" : String(value);
}

/* quotaUsageRows transforms the raw owner list into rows for the Usage
   table.  The "none:" pseudo-owner (left over from auth.mode: none) is
   hidden when it has zero agents, and shown with a special label and a
   dash in the Limit column when it has agents. */
export function quotaUsageRows(owners) {
  return owners
    .filter((o) => !(o.subject === "none:" && o.agentsUsed === 0))
    .map((o) => {
      if (o.subject === "none:") {
        return {
          ...o,
          label: "unowned (from auth.mode: none)",
          limitDisplay: "\u2014",
        };
      }
      return {
        ...o,
        label: o.name || o.subject,
        limitDisplay:
          o.role === "admin"
            ? "admin"
            : o.agentLimit == null
              ? "unlimited"
              : o.agentLimit,
      };
    });
}

/* quotaOwnerSuggestions returns the list of owner subjects for the
   datalist when adding a quota override.  The "none:" pseudo-owner is
   excluded because nobody can sign in as it. */
export function quotaOwnerSuggestions(owners) {
  return owners.filter((o) => o.subject !== "none:");
}
