import React from "react";
import { PageHeader } from "../ui/PageHeader";
import { DOCS } from "../../lib/docsLinks";
import { AskHelperControl } from "../helper/AskHelperControl.jsx";

// The Settings groups (#1195), in sub-navigation order. The IDs are the
// URL segment: /settings/<id>.
export const SETTINGS_GROUPS = [
  { id: "defaults", heading: "Configure", title: "Agent defaults", description: "What a new agent gets when the create form leaves a field blank." },
  { id: "storage", title: "Storage", description: "Volumes for new agents. Existing agents keep their StorageClass and sizes." },
  { id: "routing", title: "Hostnames and routing", description: "How an agent's web UI, terminal and capability URLs are published." },
  { id: "policy", title: "Agent policies", description: "What non-admins may set on their own agents. Admins can always set everything." },
  { id: "users", title: "Users and access", description: "Agent limits per user, who owns what, and API key lifetimes." },
  { id: "sandbox-permissions", title: "Sandbox permissions", description: "Permission sets agents can use in their K8s sandbox namespace." },
  { id: "ask-helper", title: "Ask helper", description: "Choose which agent can answer questions from the app." },
  { id: "chat", title: "Chat", description: "Chat history, limits for conversations, and the Telegram bot." },
  { id: "backup", heading: "Operate", title: "Backup and restore", description: "One encrypted file with AgentHive's configuration and the list of agents. Agents' volumes aren't in it." },
  { id: "status", title: "Cluster status", description: "Read-only. Set in the agenthive chart; shown here so you can check them.", readOnly: true },
];

export function settingsGroup(id) {
  return SETTINGS_GROUPS.find((g) => g.id === id) || SETTINGS_GROUPS[0];
}

export function SettingsShell({ group, dirtyGroups, onGroupChange, children, isAdmin = false, onCreateHelper, chatStatus, telegramBot = "unknown" }) {
  const current = settingsGroup(group);
  const visibleGroups = SETTINGS_GROUPS.filter((item) => item.id !== "ask-helper" || isAdmin);
  return <div>
    <PageHeader title="Settings" subtitle={<>Fleet-wide configuration. Changes apply to agents created or updated afterward. <a href={DOCS.settingsPage} target="_blank" rel="noopener" className="text-xs text-accent hover:underline">Learn more</a></>} actions={<AskHelperControl isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID={current.id === "chat" ? "settings/chat" : "settings/page"} conversationKey={`settings-${current.id}`} values={current.id === "chat" ? { group: current.id, chatState: !chatStatus ? "unavailable" : !chatStatus.enabled ? "off" : chatStatus.available ? "on" : "unavailable", telegramBot } : { group: current.id }} />} />
    <div className="grid grid-cols-1 gap-8 md:grid-cols-[200px_minmax(0,1100px)]">
      <nav aria-label="Settings groups" className="md:sticky md:top-6 md:self-start">
        <ul className="space-y-0.5">
          {visibleGroups.map((g) => <li key={g.id}>
            {g.heading && <div className={`px-3 pb-1.5 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground ${g.id === SETTINGS_GROUPS[0].id ? "" : "mt-5"}`}>{g.heading}</div>}
            <a href={`/settings/${g.id}`} aria-current={g.id === current.id ? "page" : undefined}
              onClick={(e) => { if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return; e.preventDefault(); if (g.id !== current.id) onGroupChange?.(g.id); }}
              className={`flex items-center justify-between gap-2 rounded-md px-3 py-1.5 text-sm ${g.id === current.id ? "bg-accent/15 font-medium text-accent" : "text-muted-foreground hover:bg-muted hover:text-foreground"}`}>
              <span className="flex items-center gap-2">{g.title}{dirtyGroups?.has(g.id) && <span className="h-1.5 w-1.5 rounded-full bg-amber-400" title="Unsaved changes" aria-label="unsaved changes" />}</span>
              {g.readOnly && <span className="text-[10px] text-muted-foreground">read-only</span>}
            </a>
          </li>)}
        </ul>
      </nav>
      <section aria-labelledby="settings-group-title" className="min-w-0">
        <div className="mb-4">
          <h2 id="settings-group-title" className="text-base font-semibold text-foreground">{current.title}</h2>
          <p className="mt-0.5 text-sm text-muted-foreground">{current.description}</p>
        </div>
        <div className="space-y-5">{children}</div>
      </section>
    </div>
  </div>;
}
