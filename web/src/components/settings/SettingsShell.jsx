import React from "react";
import { PageHeader } from "../ui/PageHeader";

const groups = [
  ["Configure", ["defaults", "Agent defaults"], ["storage", "Storage"], ["routing", "Hostnames and routing"], ["policy", "Agent policies"], ["users", "Users and access"]],
  ["Operate", ["backup", "Backup and restore"], ["status", "Cluster status"]],
];

export function SettingsShell({ group = "defaults", onGroupChange, children }) {
  return <div>
    <PageHeader title="Settings" subtitle="Configure and operate AgentHive." />
    <div className="grid grid-cols-1 gap-6 md:grid-cols-[190px_minmax(0,1100px)]">
      <nav aria-label="Settings" className="space-y-5">
        {groups.map(([heading, ...items]) => <section key={heading}>
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{heading}</h3>
          <ul className="space-y-1">{items.map(([id, label]) => <li key={id}>
            <button type="button" onClick={() => onGroupChange?.(id)} aria-current={group === id ? "page" : undefined}
              className={`w-full rounded px-3 py-2 text-left text-sm ${group === id ? "bg-accent text-accent-foreground" : "hover:bg-muted"}`}>{label}</button>
          </li>)}</ul>
        </section>)}
      </nav>
      <main className="min-w-0">{children}</main>
    </div>
  </div>;
}
