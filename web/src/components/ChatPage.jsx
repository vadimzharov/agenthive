import React, { useCallback, useEffect, useReducer, useRef, useState } from "react";
import { MessageSquare, RefreshCw, Send, XCircle } from "lucide-react";
import { buttonLabel, telegramChannel } from "../lib/chatTelegram.js";
import { TelegramConnectDialog } from "./TelegramConnectDialog.jsx";
import { api } from "../lib/api.js";
import { cn, formatRelativeTime } from "../lib/utils.js";
import { PAGE_SIZE, channelLabel, chatEmptyState, chatReducer, createChatState, deliveryLabel, oldestLoaded, telegramOffer, visibleQuestions } from "../lib/chat.js";
import { effectiveOwner, ownerLabel } from "../lib/owner.js";
import { Button } from "./ui/button.jsx";
import { Textarea } from "./ui/input.jsx";
import { ConfirmDialog } from "./ui/confirm-dialog.jsx";
import { PageHeader } from "./ui/PageHeader.jsx";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";
import { DOCS } from "../lib/docsLinks.js";
import { Select, SelectTrigger, SelectValue, SelectContent, SelectItem } from "./ui/select.jsx";

const TABS = [
  { id: "open", label: "Waiting for you" },
  { id: "all", label: "All" },
];
const ALL_AGENTS = "all"; // Select items can't have an empty value
const REFRESH_MS = 5000;

function Notice({ title, children }) {
  return (
    <div className="flex flex-col items-center justify-center py-20 text-center">
      <MessageSquare className="h-12 w-12 text-muted-foreground mb-4" />
      <h3 className="text-lg font-medium mb-2">{title}</h3>
      <div className="space-y-2 text-sm text-muted-foreground">{children}</div>
    </div>
  );
}

function ChatEmptyNotice({ state, tab, onNavigate }) {
  if (state === "setup") return <Notice title="No agent can ask you questions yet.">
    <p>Chat shows questions your agents ask and lets you send an answer back.</p>
    <p>Add the <strong>Chat</strong> capability with <strong>Edit</strong> on a persistent agent.</p>
    <Button variant="secondary" onClick={() => onNavigate({ type: "agents" })}>Agents</Button>
  </Notice>;
  if (state === "test") return <Notice title="No questions yet.">
    <p>To test Chat, open the terminal of an agent that has it and enter: <code className="select-all rounded bg-muted px-1 py-0.5">Ask me a question with ah ask owner, then tell me my answer.</code></p>
  </Notice>;
  return <Notice title={tab === "all" ? "No questions yet." : "No questions are waiting for you."} />;
}

// `agent` comes from the URL (/chat?agent=<id>). `status` is GET /api/chat,
// polled once in App.jsx; onChanged refreshes it after an answer.
export function ChatPage({ agent = "", instances, instancesLoading = false, status, onChanged, onNavigate, isAdmin = false, onCreateHelper, user, authMode }) {
  const [state, dispatch] = useReducer(chatReducer, agent, createChatState);
  const stateRef = useRef(state);
  stateRef.current = state;
  const [busy, setBusy] = useState({}); // id → true while a request runs
  const [cardErrors, setCardErrors] = useState({}); // id → message
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [dismissing, setDismissing] = useState(null); // the question to dismiss
  const [telegram, setTelegram] = useState(null); // the channel, null without a bot
  const [telegramLoaded, setTelegramLoaded] = useState(false);
  const [historyKnown, setHistoryKnown] = useState(false);
  const [hasQuestions, setHasQuestions] = useState(false);
  const [telegramOpen, setTelegramOpen] = useState(false);
  const available = !!(status?.enabled && status?.available);

  useEffect(() => {
    if (!available) return undefined;
    let active = true;
    // Nothing about Telegram if this fails: Chat works without it.
    api.getChatChannels().then((r) => { if (active) { setTelegram(telegramChannel(r)); setTelegramLoaded(true); } }).catch(() => {});
    return () => { active = false; };
  }, [available]);

  useEffect(() => {
    if (!available) { setHistoryKnown(true); setHasQuestions(false); return undefined; }
    let active = true;
    setHistoryKnown(false);
    api.getChatQuestions({ limit: 1 }).then((page) => {
      if (active) { setHasQuestions((page.questions || []).length > 0); setHistoryKnown(true); }
    }).catch(() => { if (active) { setHasQuestions(true); setHistoryKnown(true); } });
    return () => { active = false; };
  }, [available]);

  useEffect(() => {
    if (stateRef.current.agent !== agent) dispatch({ type: "show", agent });
  }, [agent]);

  const query = useCallback((extra) => {
    const { tab, agent: agentId } = stateRef.current;
    return { status: tab === "open" ? "open" : "", agent: agentId, limit: PAGE_SIZE, ...extra };
  }, []);

  const refresh = useCallback(async () => {
    const { gen, rev, pinned } = stateRef.current;
    try {
      const page = await api.getChatQuestions(query());
      dispatch({ type: "page", gen, rev, questions: page.questions || [], more: !!page.more });
      // Cards that stay in "Waiting for you" aren't in its page any more.
      const listed = new Set((page.questions || []).map((q) => q.id));
      await Promise.all(Object.keys(pinned).filter((id) => !listed.has(Number(id))).map(async (id) => {
        const question = await api.getChatQuestion(id);
        dispatch({ type: "question", gen, rev, question });
      }));
    } catch (err) {
      dispatch({ type: "failed", gen, error: `Couldn't load the questions: ${err.message}` });
    }
  }, [query]);

  // Load on every change of tab, agent or availability, then keep refreshing
  // while the browser tab is visible. The next refresh waits for the last one.
  useEffect(() => {
    if (!available) return undefined;
    let stopped = false;
    let timer;
    const loop = async () => {
      if (document.visibilityState === "visible") await refresh();
      if (!stopped) timer = setTimeout(loop, REFRESH_MS);
    };
    loop();
    return () => { stopped = true; clearTimeout(timer); };
  }, [available, state.gen, refresh]);

  // Runs one request for a card, with its error shown on the card.
  async function act(id, request) {
    setBusy((b) => ({ ...b, [id]: true }));
    setCardErrors((e) => ({ ...e, [id]: "" }));
    try {
      await request();
    } catch (err) {
      setCardErrors((e) => ({ ...e, [id]: err.message }));
    } finally {
      setBusy((b) => ({ ...b, [id]: false }));
    }
  }

  const answer = (id) => {
    const text = (stateRef.current.drafts[id] || "").trim();
    if (!text || busy[id]) return;
    act(id, async () => {
      try {
        dispatch({ type: "answered", question: await api.answerChatQuestion(id, text) });
      } catch (err) {
        if (err.status !== 409 || !err.body?.question) throw err;
        dispatch({ type: "conflict", question: err.body.question });
      }
      onChanged?.();
    });
  };

  const redeliver = (id) => act(id, async () => {
    dispatch({ type: "question", question: await api.redeliverChatQuestion(id) });
  });

  // ConfirmDialog shows a thrown error itself and stays open.
  const dismiss = async () => {
    dispatch({ type: "dismissed", question: await api.dismissChatQuestion(dismissing.id) });
    onChanged?.();
  };

  const loadOlder = async () => {
    const { gen } = stateRef.current;
    setLoadingOlder(true);
    try {
      const page = await api.getChatQuestions(query({ before: oldestLoaded(stateRef.current) }));
      dispatch({ type: "older", gen, questions: page.questions || [], more: !!page.more });
    } catch (err) {
      dispatch({ type: "failed", gen, error: `Couldn't load older questions: ${err.message}` });
    } finally {
      setLoadingOlder(false);
    }
  };

  const questions = visibleQuestions(state);
  useEffect(() => { if (state.questions.length > 0) setHasQuestions(true); }, [state.questions.length]);
  const ownInstances = (instances || []).filter((i) => authMode === "none" || effectiveOwner(i.spec.owner) === effectiveOwner(user?.subject));
  const persistentInstances = ownInstances.filter((i) => i.spec.mode !== "task");
  const chatInstances = persistentInstances.filter((i) => Object.hasOwn(i.spec.capabilities || {}, "chat"));
  const telegramBot = !available || !telegramLoaded ? "unknown" : telegram ? "configured" : "not configured";
  const telegramAccount = !telegram ? (telegramLoaded ? "not linked" : "unknown") : telegram.blocked ? "blocked" : telegram.linked ? "linked" : "not linked";
  const offer = available ? telegramOffer({ channel: telegram, loaded: telegramLoaded, isAdmin }) : "";
  const helperValues = {
    chatState: !status ? "unavailable" : !status.enabled ? "off" : status.available ? "on" : "unavailable",
    telegramBot,
    telegramAccount,
    openQuestions: status?.openQuestions,
    agentsWithChat: chatInstances.length,
    agentCount: persistentInstances.length,
    tab: state.tab,
  };
  const agents = new Map();
  for (const i of instances || []) if (i.spec.mode !== "task") agents.set(i.spec.id, i.spec.name);
  for (const q of state.questions) agents.set(q.agentId, q.agentName);
  if (agent && !agents.has(agent)) agents.set(agent, agent);

  let content;
  if (!status) {
    content = <p className="py-20 text-center text-sm text-muted-foreground">Loading…</p>;
  } else if (!status.enabled) {
    content = (
      <Notice title="Chat is off">
        <p>An administrator turns it on with <code className="text-xs bg-muted px-1 py-0.5 rounded">chat.enabled</code> in the Helm chart.</p>
      </Notice>
    );
  } else if (!available && !state.loaded) {
    content = <Notice title="Chat isn't available right now"><p>{status.reason}</p><p>This page tries again by itself.</p></Notice>;
  } else if (!state.loaded || instancesLoading || !historyKnown) {
    content = <p className="py-20 text-center text-sm text-muted-foreground">Loading…</p>;
  } else {
    const error = available ? state.error : `Chat isn't available right now: ${status.reason}`;
    const older = state.more && (
      <div className="flex justify-center">
        <Button variant="secondary" onClick={loadOlder} disabled={loadingOlder} className="min-h-[40px]">
          {loadingOlder ? "Loading…" : state.tab === "open" ? "Load older questions" : "Load more"}
        </Button>
      </div>
    );
    content = (
      <>
        {error && <p role="alert" className="mb-4 rounded-md border border-destructive/50 p-3 text-sm text-destructive">{error}</p>}
        {questions.length === 0 && !state.more ? (
          !error && <ChatEmptyNotice state={chatEmptyState({ agentsWithChat: chatInstances.length, hasQuestions, agentFilter: agent })} tab={state.tab} onNavigate={onNavigate} />
        ) : (
          <div className="space-y-4">
            {state.tab === "open" && older}
            {questions.map((q) => (
              <QuestionCard
                key={q.id}
                question={q}
                draft={state.drafts[q.id] || ""}
                conflict={!!state.conflicts[q.id]}
                pinned={state.tab === "open" && q.status !== "open"}
                busy={!!busy[q.id]}
                error={cardErrors[q.id]}
                onDraft={(text) => dispatch({ type: "draft", id: q.id, text })}
                onAnswer={() => answer(q.id)}
                onDismiss={() => setDismissing(q)}
                onRedeliver={() => redeliver(q.id)}
                onHide={() => dispatch({ type: "hide", id: q.id })}
                onOpenAgent={() => onNavigate({ type: "agent", id: q.agentId, tab: "terminal" })}
              />
            ))}
            {state.tab === "all" && older}
          </div>
        )}
      </>
    );
  }

  return (
    <div className="max-w-3xl">
      <PageHeader
        title="Chat"
        subtitle={<>Questions from your agents. Your answer goes back to the session that asked. <a href={DOCS.chatPage} target="_blank" rel="noopener" className="text-xs text-accent hover:underline">Learn more</a></>}
        actions={<>
          <AskHelperControl isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="chat/page" conversationKey="chat-page" values={helperValues} />
          {status?.enabled && <>
            <div className="flex rounded-md border border-border overflow-hidden" role="group" aria-label="Which questions to show">
              {TABS.map((t) => (
                <button
                  key={t.id}
                  type="button"
                  aria-pressed={state.tab === t.id}
                  onClick={() => state.tab !== t.id && dispatch({ type: "show", tab: t.id })}
                  className={cn(
                    "min-h-[40px] px-3 text-sm transition-colors",
                    state.tab === t.id ? "bg-accent/10 text-accent font-medium" : "text-muted-foreground hover:bg-muted hover:text-foreground"
                  )}
                >
                  {t.label}
                </button>
              ))}
            </div>
            <div className="w-48">
              <Select
                value={agent || ALL_AGENTS}
                onValueChange={(id) => onNavigate(id === ALL_AGENTS ? { type: "chat" } : { type: "chat", agent: id })}
              >
                <SelectTrigger className="min-h-[40px]" aria-label="Agent"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value={ALL_AGENTS}>All agents</SelectItem>
                  {[...agents].sort((a, b) => a[1].localeCompare(b[1])).map(([id, name]) => <SelectItem key={id} value={id}>{name}</SelectItem>)}
                </SelectContent>
              </Select>
            </div>
            {offer === "account" && <Button type="button" variant="secondary" className="min-h-[40px]" onClick={() => setTelegramOpen(true)}>{buttonLabel(telegram)}</Button>}
            {offer === "setup" && <Button type="button" variant="secondary" className="min-h-[40px]" onClick={() => onNavigate({ type: "settings", group: "chat" })}>Set up Telegram</Button>}
          </>}
        </>}
      />
      <p className="sr-only" aria-live="polite">{state.announcement}</p>
      {offer === "ask-admin" && <p className="mb-4 text-xs text-muted-foreground">To answer in Telegram, ask an administrator to add a bot under Settings, Chat.</p>}
      {content}
      {telegram && telegramOpen && <TelegramConnectDialog channel={telegram} onChannel={setTelegram} onClose={() => setTelegramOpen(false)} />}
      <ConfirmDialog
        open={!!dismissing}
        onOpenChange={(open) => !open && setDismissing(null)}
        title={dismissing ? `Dismiss question ${dismissing.id}?` : ""}
        description="The agent won't get an answer to it."
        confirmLabel="Dismiss"
        onConfirm={dismiss}
      />
    </div>
  );
}

function PlainText({ children, className }) {
  return <div className={cn("text-sm whitespace-pre-wrap [overflow-wrap:anywhere] bg-muted/30 rounded-md p-3", className)}>{children}</div>;
}

function QuestionCard({ question, draft, conflict, pinned, busy, error, onDraft, onAnswer, onDismiss, onRedeliver, onHide, onOpenAgent }) {
  const { id, kind, agentName, text, status, answer, delivery, detail, createdAt, waiting } = question;
  const isNote = kind === "note";
  const isOpen = !isNote && status === "open";
  return (
    <article className="rounded-lg border border-border bg-card p-4 space-y-3" aria-label={`${isNote ? "Note" : "Question"} ${id} from ${agentName}`}>
      <div className="flex items-center gap-x-3 gap-y-1 flex-wrap text-xs text-muted-foreground">
        <span className="font-mono text-sm">#{id}</span>
        <button type="button" onClick={onOpenAgent} className="min-h-[40px] sm:min-h-0 text-sm font-medium text-accent hover:underline [overflow-wrap:anywhere] text-left">{agentName}</button>
        <span title={new Date(createdAt).toLocaleString()}>{formatRelativeTime(createdAt)}</span>
        {isNote && <span>Note, no answer needed</span>}
        {isOpen && waiting && <span className="text-amber-400" title="The agent gets your answer within seconds">Agent is waiting</span>}
      </div>
      <PlainText>{text}</PlainText>

      {isOpen && (
        <div className="space-y-2">
          <Textarea
            value={draft}
            onChange={(e) => onDraft(e.target.value)}
            onKeyDown={(e) => {
              if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                e.preventDefault();
                onAnswer();
              }
            }}
            placeholder="Your answer (Ctrl+Enter sends it)"
            aria-label={`Answer to question ${id}`}
            className="min-h-[80px] resize-y"
          />
          <div className="flex items-center gap-2">
            <Button size="sm" onClick={onAnswer} disabled={busy || !draft.trim()} className="gap-1.5 min-h-[40px]">
              <Send className="h-3.5 w-3.5" />{busy ? "Sending…" : "Send answer"}
            </Button>
            <Button size="sm" variant="ghost" onClick={onDismiss} disabled={busy} className="gap-1.5 min-h-[40px] text-muted-foreground">
              <XCircle className="h-3.5 w-3.5" />Dismiss
            </Button>
          </div>
        </div>
      )}

      {status === "answered" && answer && (
        <div className="space-y-2">
          {conflict && <p className="text-sm text-amber-400">Somebody else answered first. This is the answer that counted:</p>}
          <PlainText className="border-l-2 border-accent/60">{answer.text}</PlainText>
          <p className="text-xs text-muted-foreground" title={new Date(answer.at).toLocaleString()}>
            Answered by {ownerLabel(answer.by)} via {channelLabel(answer.channel)}, {formatRelativeTime(answer.at)}
          </p>
          {delivery && delivery !== "none" && (
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <span className={delivery === "failed" ? "text-destructive" : delivery === "delivered" ? "text-emerald-400" : "text-amber-400"}>
                {deliveryLabel(delivery, detail)}
              </span>
              {delivery === "failed" && (
                <Button size="sm" variant="ghost" onClick={onRedeliver} disabled={busy} className="gap-1 min-h-[40px]">
                  <RefreshCw className="h-3 w-3" />Try again
                </Button>
              )}
            </div>
          )}
        </div>
      )}
      {status === "closed" && <p className="text-xs text-muted-foreground">Dismissed. The agent didn't get an answer.</p>}
      {!isOpen && draft && (
        <div className="space-y-1">
          <p className="text-xs text-muted-foreground">Your text, not sent:</p>
          <PlainText>{draft}</PlainText>
        </div>
      )}
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      {(pinned || (!isOpen && draft)) && (
        <Button size="sm" variant="ghost" onClick={onHide} className="min-h-[40px] text-muted-foreground">{pinned ? "Hide" : "Discard text"}</Button>
      )}
    </article>
  );
}
