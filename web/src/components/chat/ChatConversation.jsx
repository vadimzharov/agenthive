import React from "react";
import { ArrowLeft, MoreVertical, Send, Terminal } from "lucide-react";
import { Button } from "../ui/button.jsx";
import { Textarea } from "../ui/input.jsx";
import { formatRelativeTime } from "../../lib/utils.js";
import { messageStateText } from "../../lib/chatConversation.js";

function PlainText({ children }) {
  return <div className="whitespace-pre-wrap [overflow-wrap:anywhere] text-sm leading-relaxed">{children}</div>;
}

function Event({ children }) {
  return <div className="flex items-center gap-3 py-2 text-center text-xs text-muted-foreground before:h-px before:flex-1 before:bg-border after:h-px after:flex-1 after:bg-border">{children}</div>;
}

function Item({ item, agentName, onShowOutput, output, outputLoading, onResend, onCancel }) {
  const mine = item.kind === "message";
  const byAgent = ["reply", "question", "note", "failure"].includes(item.kind);
  const label = mine ? "You" : byAgent ? agentName : "AgentHive";
  const icon = mine ? "You" : agentName.slice(0, 2);
  return (
    <article className="grid grid-cols-[30px_minmax(0,1fr)] gap-x-3" aria-label={`${label}, ${formatRelativeTime(item.at)}`}>
      <div className={`grid h-[30px] w-[30px] place-items-center rounded-lg text-xs font-semibold ${mine ? "bg-accent/15 text-accent" : "bg-muted text-muted-foreground"}`}>{icon}</div>
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2 text-sm"><strong>{label}</strong><time className="text-xs text-muted-foreground" dateTime={item.at}>{formatRelativeTime(item.at)}</time>{item.kind === "working" && <span className="text-xs text-sky-400">Working</span>}</div>
        {item.kind === "question" && <p className="mt-2 text-xs font-semibold text-accent">Question for you</p>}
        {item.kind === "failure" ? <div className="mt-2 rounded-md border border-destructive/50 p-3"><strong>The run failed, there's no answer</strong><p className="mt-1 text-sm text-muted-foreground">{item.text}</p>{item.canResend && <Button type="button" variant="secondary" className="mt-3 min-h-10" onClick={() => onResend(item.id)}>Send again</Button>}</div> : <div className="mt-1"><PlainText>{item.text}</PlainText></div>}
        {item.kind === "message" && <div className="mt-2 flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
          {messageStateText(item) && <span>{messageStateText(item)}</span>}
          {item.state === "waiting" && onCancel && <button type="button" className="min-h-10 underline underline-offset-2" onClick={() => onCancel(item.id)}>Cancel message</button>}
          {item.canResend && <button type="button" className="min-h-10 underline underline-offset-2" onClick={() => onResend(item.id)}>Send again</button>}
        </div>}
        {item.run?.id && <div className="mt-2">
          <button type="button" className="min-h-10 text-xs text-muted-foreground underline underline-offset-2" onClick={() => onShowOutput(item.run.id)}>{outputLoading ? "Loading output…" : "Show output"}</button>
          {output != null && <pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap rounded-md border border-border bg-background p-3 font-mono text-xs text-muted-foreground">{output || "No output yet."}</pre>}
        </div>}
        {item.kind === "question" && item.question?.answer && <div className="mt-2 rounded border-l-2 border-accent/60 pl-3"><PlainText>{item.question.answer.text}</PlainText></div>}
      </div>
    </article>
  );
}

export function ChatConversation({ detail, state, agent, draft, onDraft, onSend, onAnswer, onDismiss, onBack, onNew, onLoadOlder, loadingOlder, onShowOutput, outputByRun, outputLoading, onResend, onCancelMessage, dismissible = false, mobile = false, errors = {} }) {
  if (!detail) return <section className="hidden min-w-0 flex-1 items-center justify-center text-sm text-muted-foreground md:flex">Select a conversation or question.</section>;
  const question = detail.kind === "question" ? detail.question : null;
  const terminal = !!question;
  const title = terminal ? `${question.kind === "note" ? "Note" : `Question ${question.id}`} from its open terminal` : detail.conversation?.title || detail.title;
  const agentName = detail.conversation?.agentName || detail.agentName || question?.agentName || "Agent";
  const conversation = detail.conversation || detail;
  const disabled = state.mode === "disabled";
  const noComposer = state.mode === "none";
  return (
    <section className={`flex min-h-0 min-w-0 flex-1 flex-col ${mobile ? "w-full" : ""}`} aria-label="Conversation">
      <header className="flex min-w-0 items-center gap-3 border-b border-border px-3 py-3 md:px-5">
        <Button type="button" variant="ghost" size="icon" className="min-h-10 min-w-10 md:hidden" aria-label="Back to list" onClick={onBack}><ArrowLeft className="h-4 w-4" /></Button>
        <div className="min-w-0"><h2 className="truncate text-sm font-semibold">{agentName}</h2><p className="truncate text-xs text-muted-foreground">{title}</p></div>
        <div className="ml-auto flex shrink-0 gap-2">
          {terminal ? <Button type="button" variant="secondary" className="min-h-10 hidden sm:inline-flex" onClick={onBack}><Terminal className="h-4 w-4" />Open terminal</Button> : <Button type="button" variant="secondary" className="min-h-10" onClick={onNew}><span className="hidden sm:inline">New conversation</span><span className="sm:hidden">New</span></Button>}
          {!terminal && <Button type="button" variant="ghost" size="icon" className="min-h-10 min-w-10" aria-label="Conversation actions" onClick={() => {}}><MoreVertical className="h-4 w-4" /></Button>}
        </div>
      </header>
      {terminal && question?.kind !== "note" && question?.status === "open" && <Event>The answer goes to the session that asked</Event>}
      {!terminal && <Event>A separate session. The agent doesn't know what happens in its open terminal.</Event>}
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-4 py-4 md:px-6" data-chat-items>
        {state.more && <div className="mb-4 flex justify-center"><Button type="button" variant="secondary" className="min-h-10" onClick={onLoadOlder} disabled={loadingOlder}>{loadingOlder ? "Loading…" : "Load older entries"}</Button></div>}
        <div className="mx-auto flex w-full max-w-[760px] flex-col gap-5">
          {terminal ? <article className="grid grid-cols-[30px_minmax(0,1fr)] gap-x-3"><div className="grid h-[30px] w-[30px] place-items-center rounded-lg bg-muted text-xs font-semibold text-muted-foreground">{agentName.slice(0, 2)}</div><div><strong className="text-sm">{agentName}</strong><div className="mt-2"><PlainText>{question?.text || detail.text}</PlainText></div>{question?.kind === "note" && <p className="mt-2 text-xs text-muted-foreground">Note, no answer needed</p>}</div></article> : (detail.items || []).map((item) => <Item key={item.id} item={item} agentName={agentName} onShowOutput={onShowOutput} output={outputByRun[item.run?.id]} outputLoading={outputLoading[item.run?.id]} onResend={onResend} onCancel={onCancelMessage} />)}
        </div>
      </div>
      {errors.action && <p role="alert" className="mx-4 mb-2 rounded border border-destructive/50 p-2 text-sm text-destructive md:mx-6">{errors.action}</p>}
      {noComposer ? <div className="border-t border-border px-4 py-4 md:px-6"><div className="mx-auto flex max-w-[760px] flex-wrap items-center justify-between gap-3 rounded-lg border border-border p-3"><div><strong className="text-sm">{state.title}</strong><p className="mt-1 text-xs text-muted-foreground">Here you can only answer its questions. To give the agent something new, use its terminal or start a conversation.</p></div><Button type="button" variant="secondary" className="min-h-10" onClick={onNew}>New conversation</Button></div></div> : (
        <div className="border-t border-border px-3 py-3 md:border-t-0 md:px-6 md:pb-5">
          {disabled && <p className="mb-2 text-sm text-muted-foreground">{state.placeholder}</p>}
          <div className="mx-auto max-w-[760px] rounded-lg border border-border bg-card p-3 focus-within:border-accent/60">
            <Textarea value={draft} onChange={(e) => onDraft(e.target.value)} disabled={disabled} aria-label={state.mode === "answer" ? "Your answer" : "Message"} placeholder={state.placeholder} className="min-h-[60px] resize-y border-0 bg-transparent p-0 font-sans shadow-none focus-visible:ring-0" onKeyDown={(e) => { if ((e.ctrlKey || e.metaKey) && e.key === "Enter") { e.preventDefault(); state.mode === "answer" ? onAnswer() : onSend(); } }} />
            <div className="mt-2 flex flex-wrap items-center gap-2 border-t border-border pt-2 text-xs text-muted-foreground"><span className="mr-auto">{state.hint || "Runs without asking for permissions, like a task"}</span>{dismissible && <Button type="button" variant="ghost" className="min-h-10" onClick={onDismiss}>Dismiss</Button>}<Button type="button" className="min-h-10" disabled={disabled || !draft.trim()} onClick={state.mode === "answer" ? onAnswer : onSend}><Send className="h-4 w-4" />{state.mode === "answer" ? "Send answer" : "Send"}</Button></div>
          </div>
        </div>
      )}
    </section>
  );
}
