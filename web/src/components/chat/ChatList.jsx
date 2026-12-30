import React from "react";
import { MessageSquare, Plus, Terminal } from "lucide-react";
import { Button } from "../ui/button.jsx";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../ui/select.jsx";
import { threadKey, threadTag } from "../../lib/chatThreads.js";
import { formatRelativeTime } from "../../lib/utils.js";

const ALL_AGENTS = "all";

function Entry({ thread, selected, onSelect }) {
  const tag = threadTag(thread);
  const terminal = thread.kind === "question" || thread.kind === "note";
  const title = thread.title || (thread.kind === "question" ? `Question ${thread.id}` : thread.agentName);
  const tone = { accent: "border-amber-500/50 text-amber-400", info: "border-sky-500/50 text-sky-400", success: "border-emerald-500/50 text-emerald-400", danger: "border-red-500/50 text-red-400" }[tag?.tone] || "border-border text-muted-foreground";
  return (
    <button type="button" onClick={() => onSelect(thread)} aria-current={selected ? "page" : undefined}
      className={`w-full rounded-md px-3 py-2.5 text-left hover:bg-muted ${selected ? "bg-muted ring-1 ring-border" : ""}`}>
      <span className="flex min-w-0 items-center gap-2 text-sm">
        {terminal ? <Terminal className="h-4 w-4 shrink-0 text-muted-foreground" /> : <MessageSquare className="h-4 w-4 shrink-0 text-muted-foreground" />}
        <span className="truncate font-medium">{thread.agentName}</span>
        <span className="ml-auto shrink-0 text-xs text-muted-foreground">{formatRelativeTime(thread.updatedAt)}</span>
      </span>
      <span className="block truncate pl-6 text-sm text-muted-foreground">{title}</span>
      {tag && <span className={`ml-6 mt-1 inline-flex rounded-full border px-2 py-0.5 text-[11px] ${tone}`}>{tag.text}</span>}
      {terminal && <span className="ml-2 text-xs text-muted-foreground">from its terminal</span>}
    </button>
  );
}

export function ChatList({ state, agents, selectedKey, onSelect, onNew, onAgentChange, onLoadMore, loadingMore, telegramAction, compact = false }) {
  const sections = [["waiting", "Waiting for you"], ["recent", "Recent"]];
  return (
    <aside className={`flex min-h-0 flex-col ${compact ? "w-full" : "w-full border-r border-border md:w-[348px] md:shrink-0"}`} aria-label="Chat list">
      <header className="flex items-center gap-2 px-4 py-4">
        <h1 className="text-lg font-semibold">Chat</h1>
        <Button type="button" variant="secondary" className="ml-auto min-h-10" onClick={onNew}><Plus className="h-4 w-4" />New</Button>
      </header>
      <div className="px-4 pb-3">
        <Select value={state.agent || ALL_AGENTS} onValueChange={(id) => onAgentChange(id === ALL_AGENTS ? "" : id)}>
          <SelectTrigger className="min-h-10" aria-label="Filter by agent"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value={ALL_AGENTS}>All agents</SelectItem>
            {agents.map((agent) => <SelectItem key={agent.id} value={agent.id}>{agent.name}</SelectItem>)}
          </SelectContent>
        </Select>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-3">
        {sections.map(([key, label]) => state[key].length > 0 && (
          <section key={key} aria-label={label}>
            <h2 className="px-3 pb-1 pt-3 text-xs text-muted-foreground">{label}</h2>
            <div className="space-y-0.5">{state[key].map((thread) => <Entry key={threadKey(thread)} thread={thread} selected={selectedKey === threadKey(thread)} onSelect={onSelect} />)}</div>
          </section>
        ))}
        {!state.waiting.length && !state.recent.length && state.loaded && <p className="px-4 py-6 text-center text-sm text-muted-foreground">No conversations or questions yet.</p>}
        {state.error && <p role="alert" className="m-2 rounded border border-destructive/50 p-2 text-sm text-destructive">{state.error}</p>}
        {state.next && <div className="flex justify-center py-3"><Button type="button" variant="ghost" className="min-h-10" onClick={onLoadMore} disabled={loadingMore}>{loadingMore ? "Loading…" : "Load more"}</Button></div>}
      </div>
      {telegramAction && <div className="border-t border-border px-4 py-3">{telegramAction}</div>}
    </aside>
  );
}
