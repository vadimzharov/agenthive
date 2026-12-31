import React from "react";
import { MessageSquare, Plus, Terminal, Users } from "lucide-react";
import { Button } from "../ui/button.jsx";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../ui/select.jsx";
import { threadKey, threadTag } from "../../lib/chatThreads.js";
import { threadTitle, threadTeam } from "../../lib/chatBetween.js";
import { cn, formatRelativeTime } from "../../lib/utils.js";

const ALL_AGENTS = "all"; // Select items can't have an empty value
const SECTIONS = [["waiting", "Waiting for you"], ["recent", "Recent"]];
const TONES = {
  accent: "border-amber-500/50 text-amber-400",
  info: "border-sky-500/50 text-sky-400",
  success: "border-emerald-500/50 text-emerald-400",
  danger: "border-red-500/50 text-red-400",
};

export function Tag({ tone, className, children }) {
  return <span className={cn("inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px]", TONES[tone] || "border-border text-muted-foreground", className)}>{children}</span>;
}

function Entry({ thread, selected, onSelect }) {
  const tag = threadTag(thread);
  const conversation = thread.kind === "conversation";
  const between = thread.between;
  const Icon = between ? Users : conversation ? MessageSquare : Terminal;
  const title = between ? threadTitle(thread) : thread.agentName;
  const team = between ? threadTeam(thread) : "";
  return (
    <button
      type="button"
      onClick={() => onSelect(thread)}
      aria-current={selected ? "true" : undefined}
      className={cn("block w-full rounded-md border border-transparent px-2.5 py-2 text-left hover:bg-muted", selected && "border-border bg-muted")}
    >
      <span className="flex min-w-0 items-center gap-2 text-sm">
        <Icon className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span className="truncate font-medium">{title}</span>
        <span className="ml-auto shrink-0 text-xs text-muted-foreground">{formatRelativeTime(thread.updatedAt)}</span>
      </span>
      <span className="mt-0.5 block truncate text-[13px] text-muted-foreground">{thread.kind === "note" && "Note: "}{thread.title}</span>
      {(tag || !conversation || team) && (
        <span className="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs text-muted-foreground">
          {tag && <Tag tone={tag.tone}>{tag.text}</Tag>}
          {!conversation && <span>{thread.fromTask ? "from a task" : "from its terminal"}</span>}
          {team && <span>team {team}</span>}
        </span>
      )}
    </button>
  );
}

// The left side: every conversation, question and note. `agents` is empty on
// the agent page, where the list has one agent.
export function ChatList({ state, agents = [], selectedKey, onSelect, onNew, canStart, onAgentChange, team, onTeamClear, onLoadMore, loadingMore, help, footer, empty }) {
  const none = !state.waiting.length && !state.recent.length && !state.next;
  return (
    <section className="flex min-h-0 w-full flex-col border-border md:w-[348px] md:shrink-0 md:border-r" aria-label="Conversations and questions">
      <header className="flex items-center gap-2 px-4 pb-3 pt-4">
        <h2 className="mr-auto text-lg font-semibold">Chat</h2>
        {help}
        <Button type="button" variant="secondary" className="min-h-10 gap-1.5 px-3" onClick={onNew} disabled={!canStart} title={canStart ? undefined : "Add the Chat capability to an agent first"}><Plus className="h-4 w-4" />New</Button>
      </header>
      {agents.length > 0 && (
        <div className="px-4 pb-2">
          <Select value={state.agent || ALL_AGENTS} onValueChange={(id) => onAgentChange(id === ALL_AGENTS ? "" : id)}>
            <SelectTrigger className="min-h-10" aria-label="Agent"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value={ALL_AGENTS}>All agents</SelectItem>
              {agents.map((agent) => <SelectItem key={agent.id} value={agent.id}>{agent.name}</SelectItem>)}
            </SelectContent>
          </Select>
        </div>
      )}
      {team && <div className="mx-4 mb-2 flex min-h-10 items-center gap-2 rounded-md border border-border px-3 text-xs"><span className="mr-auto">Team: {state.waiting.find((t) => t.between?.teamId === team)?.between.teamName || state.recent.find((t) => t.between?.teamId === team)?.between.teamName || team}</span><button type="button" className="min-h-10 underline" onClick={onTeamClear}>Show all</button></div>}
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-3">
        {SECTIONS.map(([key, label]) => state[key].length > 0 && (
          <section key={key} aria-label={label}>
            <h3 className="px-2.5 pb-1 pt-3 text-xs text-muted-foreground">{label}</h3>
            {state[key].map((thread) => <Entry key={threadKey(thread)} thread={thread} selected={selectedKey === threadKey(thread)} onSelect={onSelect} />)}
          </section>
        ))}
        {none && <div className="space-y-2 px-2.5 py-6 text-sm text-muted-foreground">{empty}</div>}
        {state.next && <div className="flex justify-center py-3"><Button type="button" variant="ghost" className="min-h-10" onClick={onLoadMore} disabled={loadingMore}>{loadingMore ? "Loading…" : "Load more"}</Button></div>}
      </div>
      {footer && <footer className="border-t border-border px-4 py-1.5 text-xs text-muted-foreground">{footer}</footer>}
    </section>
  );
}
