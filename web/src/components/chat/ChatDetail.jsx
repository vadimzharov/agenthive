import React, { useLayoutEffect, useRef } from "react";
import { ArrowLeft, ListTodo, MoreVertical, Pause, Play, Plus, Send, Square, Terminal } from "lucide-react";
import { lastEntryOfRun, withActiveRun } from "../../lib/chatConversation.js";
import { betweenDeliveryText, betweenHeaderSubtitle, betweenHeaderTitle, closedReason, deliveryItemForReply, deliveryTone, isBetweenAgents, isClosed, workingAgent } from "../../lib/chatBetween.js";
import { Button } from "../ui/button.jsx";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../ui/dropdown-menu.jsx";
import { Textarea } from "../ui/input.jsx";
import { Bar, ChatEntry, LinkButton, PlainText, TerminalEntry } from "./ChatEntry.jsx";

// The place a question came from, with the button that opens it.
function OriginButton({ question, onOpen }) {
  const task = !!question.origin?.taskId;
  const Icon = task ? ListTodo : Terminal;
  return <Button type="button" variant="secondary" className="min-h-10 shrink-0 gap-1.5" onClick={() => onOpen(task ? "tasks" : "terminal")}><Icon className="h-4 w-4" />{task ? "Open tasks" : "Open terminal"}</Button>;
}

function Composer({ composer, draft, sending, onDraft, onSend, onDismiss }) {
  const disabled = composer.mode === "disabled";
  const answer = composer.mode === "answer";
  return (
    <form className="mx-auto w-full max-w-[760px] shrink-0 rounded-lg border border-border bg-card p-3 focus-within:border-accent/60" onSubmit={(e) => { e.preventDefault(); onSend(); }}>
      <Textarea
        value={draft}
        onChange={(e) => onDraft(e.target.value)}
        onKeyDown={(e) => { if ((e.ctrlKey || e.metaKey) && e.key === "Enter") { e.preventDefault(); onSend(); } }}
        disabled={disabled}
        aria-label={answer ? `Answer to question ${composer.question.id}` : "Message"}
        placeholder={composer.placeholder}
        rows={2}
        className="max-h-60 min-h-[52px] resize-y border-0 bg-transparent p-0 font-sans shadow-none focus-visible:ring-0"
      />
      <div className="mt-2 flex items-center gap-2">
        <span className="mr-auto text-xs text-muted-foreground">{composer.hint}</span>
        {answer && <Button type="button" variant="ghost" className="min-h-10 px-3 text-muted-foreground" onClick={() => onDismiss(composer.question)} disabled={sending}>Dismiss</Button>}
        <Button type="submit" className="min-h-10 shrink-0 gap-1.5" title="Ctrl+Enter" disabled={disabled || sending || !draft.trim()}><Send className="h-4 w-4" />{sending ? "Sending…" : answer ? "Send answer" : "Send"}</Button>
      </div>
    </form>
  );
}

// The right side: one conversation, or one question or note from a terminal
// or a task. `state` is the conversation's (chatConversation.js), `question`
// is set for the others.
export function ChatDetail({
  entryKey, state, question, agent, me, composer, draft, unsent, outputs, busy, error, loadingOlder, actions,
}) {
  const pane = useRef(null);
  const place = useRef({ key: "", atEnd: true, height: 0, first: 0 });
  const conversation = state?.conversation;
  const between = conversation?.between;
  const isBetween = isBetweenAgents(conversation);
  const closed = isClosed(conversation);
  const items = conversation ? withActiveRun(state.items, conversation.run, conversation.state === "asking" || conversation.state === "asking-agent") : [];
  const first = state?.items[0]?.id || 0;
  const run = conversation?.run;

  // Open an entry at its end, and follow what's new only from there. Older
  // entries that are loaded above don't move what's being read.
  useLayoutEffect(() => {
    const el = pane.current;
    if (!el) return;
    const p = place.current;
    if (p.key !== entryKey) Object.assign(p, { key: entryKey, atEnd: true });
    else if (!p.atEnd && first < p.first) el.scrollTop += el.scrollHeight - p.height;
    if (p.atEnd) el.scrollTop = el.scrollHeight;
    p.first = first;
    p.height = el.scrollHeight;
  });

  const name = conversation?.agentName || question?.agentName || agent?.name || "";
  const activePeer = isBetween ? workingAgent(conversation) : null;
  const source = question?.origin?.taskId ? "from a task" : "from its open terminal";
  const subtitle = question ? `${question.kind === "note" ? "Note" : `Question ${question.id}`} ${source}` : conversation?.title;
  const startNew = agent?.exists && agent.hasChat && (
    <Button type="button" variant="secondary" className="min-h-10 shrink-0 gap-1.5 px-3" onClick={actions.startNew} aria-label="New conversation">
      <Plus className="h-4 w-4" /><span className="hidden sm:inline">New conversation</span>
    </Button>
  );
  const lastOfRun = lastEntryOfRun(items);
  const stopped = conversation && agent?.exists && agent.stopped;
  const rejected = conversation?.state === "rejected";

  // --- Between-agent conversation ---
  const betweenTitle = between ? betweenHeaderTitle(between) : "";
  const betweenSubtitle = between ? betweenHeaderSubtitle(between) : "";
  const paused = conversation?.state === "paused";

  const headerTitle = between ? betweenTitle : name || "Chat";
  const headerSubtitle = between ? betweenSubtitle : subtitle;

  return (
    <section className="flex min-h-0 min-w-0 flex-1 flex-col" aria-label={headerSubtitle || "Conversation"}>
      <header className="flex items-center gap-2 border-b border-border px-3 py-3 md:px-5">
        <Button type="button" variant="ghost" className="h-10 w-10 shrink-0 p-0 md:hidden" aria-label="Back to the list" onClick={actions.back}><ArrowLeft className="h-4 w-4" /></Button>
        <div className="mr-auto min-w-0">
          <h2 className="truncate text-[15px] font-semibold">{headerTitle}</h2>
          <p className="truncate text-xs text-muted-foreground">{headerSubtitle}</p>
        </div>
        {question && agent?.exists && <OriginButton question={question} onOpen={actions.openAgent} />}
        {conversation && <>
          {isBetween && paused && !closed && (
            <div className="hidden gap-1.5 sm:flex">
              <Button type="button" variant="secondary" className="min-h-10 gap-1.5" onClick={actions.continue} disabled={busy}><Play className="h-4 w-4" />Continue</Button>
              <Button type="button" variant="secondary" className="min-h-10 gap-1.5" onClick={actions.stopConversation} disabled={busy}><Square className="h-4 w-4" />Stop</Button>
            </div>
          )}
          {isBetween && !paused && !closed && (
            <div className="hidden gap-1.5 sm:flex">
              <Button type="button" variant="secondary" className="min-h-10 gap-1.5" onClick={actions.pause} disabled={busy}><Pause className="h-4 w-4" />Pause</Button>
              <Button type="button" variant="secondary" className="min-h-10 gap-1.5" onClick={actions.stopConversation} disabled={busy}><Square className="h-4 w-4" />Stop</Button>
            </div>
          )}
          {startNew}
          <DropdownMenu>
            <DropdownMenuTrigger asChild><Button type="button" variant="ghost" className="h-10 w-10 shrink-0 p-0" aria-label="More"><MoreVertical className="h-4 w-4" /></Button></DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {isBetween && !closed && (paused
                ? <DropdownMenuItem onSelect={actions.continue}>Continue</DropdownMenuItem>
                : <DropdownMenuItem onSelect={actions.pause}>Pause</DropdownMenuItem>)}
              {isBetween && !closed && <DropdownMenuItem destructive onSelect={actions.stopConversation}>Stop conversation</DropdownMenuItem>}
              {isBetween && <><DropdownMenuItem onSelect={() => actions.startNew(between.from.agentId)}>New conversation with {between.from.agentName}</DropdownMenuItem><DropdownMenuItem onSelect={() => actions.startNew(between.to.agentId)}>New conversation with {between.to.agentName}</DropdownMenuItem></>}
              {agent?.exists && <DropdownMenuItem onSelect={() => actions.openAgent("chat")}>Open agent</DropdownMenuItem>}
              <DropdownMenuItem destructive disabled={!!run} disabledReason="Stop the run first" onSelect={actions.remove}>Delete conversation</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </>}
      </header>

      <div ref={pane} className="min-h-0 flex-1 overflow-y-auto px-4 py-4 md:px-6" onScroll={(e) => { const p = e.currentTarget; place.current.atEnd = p.scrollHeight - p.scrollTop - p.clientHeight < 40; }}>
        <div className="mx-auto flex w-full max-w-[760px] flex-col gap-4">
          {isBetween && paused && <Bar title={betweenSubtitle}>
            {between.pausedByOwner ? "You paused this conversation. Continue lets the agents talk again; Stop tells the waiting agent and ends the conversation without an answer." : "The agents paused after reaching the message limit across all their conversations. Continue lets them talk again; Stop tells the waiting agent and ends the conversation without an answer."}
          </Bar>}
          {isBetween && closed && <Bar title={`Closed${closedReason(between) ? `. ${closedReason(between)}` : ""}`}>
            You can still read this conversation, but nobody can continue it.
          </Bar>}
          {isBetween && !closed && <p className="text-center text-xs text-muted-foreground">
            {between.from.agentName} asked {between.to.agentName}, the {between.to.role}{between.fromConversationId ? <> from a conversation with you. <LinkButton className="min-h-6" onClick={() => actions.openBetween(between.fromConversationId)}>Open</LinkButton></> : " from its open terminal."}
          </p>}
          {state?.more && <LinkButton className="self-center text-xs text-muted-foreground" onClick={actions.loadOlder} disabled={loadingOlder}>{loadingOlder ? "Loading…" : "Load older entries"}</LinkButton>}
          {conversation && !state.more && !isBetween && <p className="flex items-center gap-3 text-center text-xs text-muted-foreground before:h-px before:flex-1 before:bg-border after:h-px after:flex-1 after:bg-border">A separate session. The agent doesn&apos;t know what happens in its open terminal.</p>}
          {!conversation && !question && !error && <p className="py-10 text-center text-sm text-muted-foreground">Loading…</p>}
          {question && <TerminalEntry question={question} me={me} busy={busy} onRedeliver={actions.redeliver} />}
          {items.map((item) => (
            <ChatEntry key={item.id} item={item.kind === "reply" && isBetween ? { ...item, deliveryItem: deliveryItemForReply(state.items, item) } : item} agentName={item.kind === "working" && activePeer ? activePeer.agentName : name} me={me} busy={busy} isLastOfRun={lastOfRun.has(item.id)} output={item.run && outputs[item.run.id]} actions={actions} isBetween={isBetween} between={between} />
          ))}
          {stopped && (
            <Bar danger={rejected} title="This agent is stopped" actions={<Button type="button" variant="secondary" className="min-h-10" onClick={actions.startAgent} disabled={busy}>Start agent</Button>}>
              Chat never starts an agent by itself. {rejected ? <>Start it, then use <strong>Send again</strong>.</> : "Start it to go on with this conversation."}
            </Bar>
          )}
          {unsent.map(({ question: q, text }) => (
            <Bar key={q.id} title={q.status === "answered" ? "This question was already answered" : "This question was dismissed"} actions={<Button type="button" variant="ghost" className="min-h-10" onClick={() => actions.discard(q.id)}>Discard text</Button>}>
              <p>Your text, not sent:</p>
              <PlainText className="mt-1 text-foreground">{text}</PlainText>
            </Bar>
          ))}
          {composer.mode === "none" && composer.title && (
            <Bar title={composer.title} actions={<>{agent?.exists && <OriginButton question={question} onOpen={actions.openAgent} />}{startNew}</>}>
              Here you can only answer its questions. To give the agent something new, use its terminal or start a conversation.
            </Bar>
          )}
        </div>
      </div>

      {(error || composer.mode !== "none") && (
        <div className="shrink-0 space-y-2 px-3 pb-3 md:px-6 md:pb-5">
          {error && <p role="alert" className="mx-auto max-w-[760px] rounded-md border border-destructive/50 px-3 py-2 text-sm text-destructive [overflow-wrap:anywhere]">{error}</p>}
          {composer.mode !== "none" && <Composer composer={composer} draft={draft} sending={busy} onDraft={actions.draft} onSend={actions.send} onDismiss={actions.dismiss} />}
        </div>
      )}
    </section>
  );
}
