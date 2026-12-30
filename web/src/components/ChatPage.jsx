import React, { useCallback, useEffect, useMemo, useReducer, useRef, useState } from "react";
import { MessageSquare } from "lucide-react";
import { api } from "../lib/api.js";
import { chatEmptyState, telegramOffer } from "../lib/chat.js";
import { effectiveOwner } from "../lib/owner.js";
import { buttonLabel, telegramChannel } from "../lib/chatTelegram.js";
import { DOCS } from "../lib/docsLinks.js";
import { threadsReducer, createThreadsState, findThread } from "../lib/chatThreads.js";
import { conversationReducer, createConversationState, conversationComposer, questionComposer, setDraft, oldestItemId, PAGE_SIZE as ITEM_PAGE_SIZE } from "../lib/chatConversation.js";
import { PageHeader } from "./ui/PageHeader.jsx";
import { Button } from "./ui/button.jsx";
import { ConfirmDialog } from "./ui/confirm-dialog.jsx";
import { Select, SelectTrigger, SelectValue, SelectContent, SelectItem } from "./ui/select.jsx";
import { AskHelperControl } from "./helper/AskHelperControl.jsx";
import { TelegramConnectDialog } from "./TelegramConnectDialog.jsx";
import { ChatList } from "./chat/ChatList.jsx";
import { ChatConversation } from "./chat/ChatConversation.jsx";
import { NewConversationDialog } from "./chat/NewConversationDialog.jsx";

const LIST_REFRESH_MS = 5000;
const DETAIL_REFRESH_MS = 3000;
const ALL_AGENTS = "all";

function Notice({ title, children }) {
  return <div className="flex flex-col items-center justify-center py-20 text-center"><MessageSquare className="mb-4 h-12 w-12 text-muted-foreground" /><h3 className="mb-2 text-lg font-medium">{title}</h3><div className="space-y-2 text-sm text-muted-foreground">{children}</div></div>;
}

function EmptyNotice({ state, onNavigate }) {
  if (state === "setup") return <Notice title="No agent can ask you questions yet."><p>Chat shows questions your agents ask and lets you send an answer back.</p><p>Add the <strong>Chat</strong> capability with <strong>Edit</strong> on a persistent agent.</p><Button variant="secondary" className="min-h-10" onClick={() => onNavigate({ type: "agents" })}>Agents</Button></Notice>;
  if (state === "test") return <Notice title="No questions yet."><p>To test Chat, open the terminal of an agent that has it and enter: <code className="select-all rounded bg-muted px-1 py-0.5">Ask me a question with ah ask owner, then tell me my answer.</code></p></Notice>;
  return <Notice title="No conversations or questions yet." />;
}

function buildAgents(instances, threads, user, authMode) {
  const result = new Map();
  for (const instance of instances || []) {
    const spec = instance.spec;
    if (!spec || spec.mode === "task" || (authMode !== "none" && effectiveOwner(spec.owner) !== effectiveOwner(user?.subject))) continue;
    result.set(spec.id, {
      id: spec.id, name: spec.name, persistent: spec.mode === "persistent",
      hasChat: Object.hasOwn(spec.capabilities || {}, "chat"), stopped: !!spec.stopped,
      busy: !!instance.status?.activeTask, deleted: false,
    });
  }
  for (const thread of threads) if (!result.has(thread.agentId)) result.set(thread.agentId, {
    id: thread.agentId, name: thread.agentName, persistent: true, hasChat: true,
    stopped: false, busy: false, deleted: true,
  });
  return [...result.values()].sort((a, b) => a.name.localeCompare(b.name));
}

export function ChatPage({ agent = "", conversation: routeConversation = "", question: routeQuestion = "", instances, instancesLoading = false, status, onChanged, onNavigate, isAdmin = false, onCreateHelper, user, authMode }) {
  const [threads, dispatchThreads] = useReducer(threadsReducer, agent, createThreadsState);
  const threadsRef = useRef(threads);
  threadsRef.current = threads;
  const [detailState, dispatchDetail] = useReducer(conversationReducer, null, createConversationState);
  const detailRef = useRef(detailState);
  detailRef.current = detailState;
  const [question, setQuestion] = useState(null);
  const [questionError, setQuestionError] = useState("");
  const [drafts, setDrafts] = useState({});
  const [telegram, setTelegram] = useState(null);
  const [telegramLoaded, setTelegramLoaded] = useState(false);
  const [telegramOpen, setTelegramOpen] = useState(false);
  const [newOpen, setNewOpen] = useState(false);
  const [dismissQuestion, setDismissQuestion] = useState(null);
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState("");
  const [loadingMore, setLoadingMore] = useState(false);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [output, setOutput] = useState({});
  const [outputLoading, setOutputLoading] = useState({});
  const [refreshEnabled, setRefreshEnabled] = useState(false);
  const visiblePane = useRef("list");
  const messagePane = useRef(null);
  const scrollAtEnd = useRef(true);
  const available = !!(status?.enabled && status?.available);
  const selectedKey = routeConversation ? `conversation-${routeConversation}` : routeQuestion ? `question-${routeQuestion}` : "";

  useEffect(() => {
    if (threadsRef.current.agent !== agent) dispatchThreads({ type: "show", agent });
  }, [agent]);

  useEffect(() => {
    if (!available) return undefined;
    let live = true;
    api.getChatChannels().then((response) => { if (live) { setTelegram(telegramChannel(response)); setTelegramLoaded(true); } }).catch(() => {});
    return () => { live = false; };
  }, [available]);

  const refreshThreads = useCallback(async () => {
    const { gen, rev, agent: filter } = threadsRef.current;
    try {
      const page = await api.getChatThreads({ agent: filter, limit: 50 });
      dispatchThreads({ type: "page", gen, rev, page });
    } catch (error) {
      dispatchThreads({ type: "failed", gen, error: `Couldn't load the list: ${error.message}` });
    }
  }, []);

  useEffect(() => {
    if (!available) return undefined;
    let stopped = false;
    let timer;
    const tick = async () => {
      if (document.visibilityState === "visible") await refreshThreads();
      if (!stopped) timer = setTimeout(tick, LIST_REFRESH_MS);
    };
    tick();
    return () => { stopped = true; clearTimeout(timer); };
  }, [available, threads.gen, refreshThreads]);

  const refreshDetail = useCallback(async () => {
    if (routeConversation) {
      const { gen, rev } = detailRef.current;
      try {
        const detail = await api.getChatConversation(routeConversation, { limit: ITEM_PAGE_SIZE });
        dispatchDetail({ type: "page", gen, rev, detail });
      } catch (error) {
        dispatchDetail({ type: "failed", gen, error: `Couldn't load the conversation: ${error.message}` });
      }
    } else if (routeQuestion) {
      try {
        const result = await api.getChatQuestion(routeQuestion);
        setQuestion(result.question || result);
        setQuestionError("");
      } catch (error) { setQuestionError(`Couldn't load the question: ${error.message}`); }
    }
  }, [routeConversation, routeQuestion]);

  useEffect(() => {
    dispatchDetail({ type: "open" });
    setQuestion(null);
    setActionError("");
    setRefreshEnabled(false);
    visiblePane.current = selectedKey ? "conversation" : "list";
    if (selectedKey) setRefreshEnabled(true);
  }, [selectedKey]);

  useEffect(() => {
    if (!selectedKey || !available) return undefined;
    let stopped = false;
    let timer;
    const tick = async () => {
      if (document.visibilityState === "visible") await refreshDetail();
      const state = detailRef.current.conversation?.state;
      const active = !routeQuestion && ["working", "asking", "waiting"].includes(state);
      if (!stopped && (active || !detailRef.current.loaded && !routeQuestion)) timer = setTimeout(tick, DETAIL_REFRESH_MS);
    };
    tick();
    return () => { stopped = true; clearTimeout(timer); };
  }, [selectedKey, available, refreshDetail, routeQuestion]);

  // Preserve position on refresh; follow only while the reader was at the end.
  useEffect(() => {
    const pane = messagePane.current;
    if (pane && scrollAtEnd.current) pane.scrollTop = pane.scrollHeight;
  }, [detailState.items.length]);

  const allThreads = useMemo(() => [...threads.waiting, ...threads.recent], [threads.waiting, threads.recent]);
  const agents = useMemo(() => buildAgents(instances, allThreads, user, authMode), [instances, allThreads, user, authMode]);
  const selected = selectedKey ? findThread(threads, selectedKey) : null;
  const selectedAgent = selected ? agents.find((entry) => entry.id === selected.agentId) : null;
  const agentStatus = selectedAgent ? { exists: !selectedAgent.deleted, hasChat: selectedAgent.hasChat, stopped: selectedAgent.stopped } : { exists: false, hasChat: false, stopped: false };
  const composer = routeConversation
    ? conversationComposer(detailState, agentStatus)
    : question ? questionComposer(question) : { mode: "none", title: "", hint: "", placeholder: "" };
  const draft = composer.draftKey ? drafts[composer.draftKey] || "" : "";
  const liveRun = detailState.items.find((item) => item.run?.startedAt && !item.run?.endedAt)?.run?.id || "";

  useEffect(() => {
    if (!liveRun) return undefined;
    let stopped = false;
    let timer;
    const poll = async () => {
      try {
        const result = await api.getChatRunOutput(liveRun);
        setOutput((current) => ({ ...current, [liveRun]: result.output }));
        if (result.running && !stopped) timer = setTimeout(poll, DETAIL_REFRESH_MS);
      } catch { /* The item remains usable if live output is temporarily unavailable. */ }
    };
    poll();
    return () => { stopped = true; clearTimeout(timer); };
  }, [liveRun]);

  function openThread(thread) {
    visiblePane.current = "conversation";
    onNavigate({ type: "chat", agent: agent || undefined, ...(thread.kind === "conversation" ? { conversation: String(thread.id) } : { question: String(thread.id) }) });
  }

  function backToList() {
    visiblePane.current = "list";
    onNavigate(agent ? { type: "chat", agent } : { type: "chat" });
  }

  async function createConversation(selectedAgent, text) {
    const result = await api.createChatConversation({ agentId: selectedAgent.id, text });
    const conversation = result.conversation;
    dispatchThreads({ type: "changed", thread: { kind: "conversation", id: conversation.id, agentId: conversation.agentId, agentName: conversation.agentName, title: conversation.title, state: conversation.state, updatedAt: conversation.updatedAt } });
    setNewOpen(false);
    onNavigate({ type: "chat", ...(agent ? { agent } : {}), conversation: String(conversation.id) });
  }

  async function send() {
    if (!draft.trim() || busy) return;
    setBusy(true); setActionError("");
    try {
      if (routeConversation && composer.mode === "answer") {
        await api.answerChatQuestion(composer.question.id, draft.trim());
        setDrafts((current) => setDraft(current, composer.draftKey, ""));
      } else if (routeQuestion && composer.mode === "answer") {
        try {
          await api.answerChatQuestion(question.id, draft.trim());
          setDrafts((current) => setDraft(current, composer.draftKey, ""));
        } catch (error) {
          if (error.status === 409 && error.body?.question) {
            setQuestion({ ...question, ...error.body.question });
            setActionError("Somebody else answered first. Your text is still here.");
          } else throw error;
        }
      } else if (routeConversation) {
        const item = await api.sendChatMessage(routeConversation, draft.trim());
        dispatchDetail({ type: "item", item });
        setDrafts((current) => setDraft(current, composer.draftKey, ""));
      }
      onChanged?.();
      refreshThreads();
      refreshDetail();
    } catch (error) { setActionError(error.message || "Couldn't send your message."); }
    finally { setBusy(false); }
  }

  async function dismiss() {
    if (!dismissQuestion) return;
    await api.dismissChatQuestion(dismissQuestion.id);
    setDismissQuestion(null);
    refreshThreads();
    refreshDetail();
  }

  async function loadMore() {
    if (!threads.next) return;
    setLoadingMore(true);
    const { gen, rev, next, agent: filter } = threadsRef.current;
    try {
      const page = await api.getChatThreads({ agent: filter, before: next, limit: 50 });
      dispatchThreads({ type: "older", gen, rev, before: next, page });
    } catch (error) { dispatchThreads({ type: "failed", gen, error: `Couldn't load more: ${error.message}` }); }
    finally { setLoadingMore(false); }
  }

  async function loadOlder() {
    if (!routeConversation) return;
    const before = oldestItemId(detailRef.current);
    setLoadingOlder(true);
    try {
      const detail = await api.getChatConversation(routeConversation, { before, limit: ITEM_PAGE_SIZE });
      dispatchDetail({ type: "older", before, detail });
    } catch (error) { setActionError(`Couldn't load older entries: ${error.message}`); }
    finally { setLoadingOlder(false); }
  }

  async function showOutput(runId) {
    setOutputLoading((current) => ({ ...current, [runId]: true }));
    try { const result = await api.getChatRunOutput(runId); setOutput((current) => ({ ...current, [runId]: result.output })); }
    catch (error) { setActionError(error.message); }
    finally { setOutputLoading((current) => ({ ...current, [runId]: false })); }
  }

  async function resend(itemId) {
    try { const item = await api.resendChatMessage(itemId); dispatchDetail({ type: "item", item }); refreshThreads(); }
    catch (error) { setActionError(error.message); }
  }

  async function cancelMessage(itemId) {
    try { const item = await api.deleteChatMessage(itemId); dispatchDetail({ type: "item", item }); }
    catch (error) { setActionError(error.message); }
  }

  const offer = available ? telegramOffer({ channel: telegram, loaded: telegramLoaded, isAdmin }) : "";
  const telegramAction = offer === "account" && telegram
    ? <button type="button" className="min-h-10 text-sm text-accent underline underline-offset-2" onClick={() => setTelegramOpen(true)}>{buttonLabel(telegram)}</button>
    : offer === "setup" ? <Button type="button" variant="secondary" className="min-h-10" onClick={() => onNavigate({ type: "settings", group: "chat" })}>Set up Telegram</Button>
      : null;
  const chatAgents = agents.filter((entry) => entry.persistent && entry.hasChat);
  const helperValues = {
    chatState: !status ? "unavailable" : !status.enabled ? "off" : status.available ? "on" : "unavailable",
    telegramBot: !telegramLoaded ? "unknown" : telegram ? "configured" : "not configured",
    telegramAccount: !telegram ? "not linked" : telegram.blocked ? "blocked" : telegram.linked ? "linked" : "not linked",
    openQuestions: status?.openQuestions, agentsWithChat: chatAgents.length,
    agentCount: agents.filter((entry) => entry.persistent).length, tab: "all",
  };

  if (!status) return <p className="py-20 text-center text-sm text-muted-foreground">Loading…</p>;
  if (!status.enabled) return <Notice title="Chat is off"><p>An administrator turns it on with <code className="rounded bg-muted px-1 py-0.5 text-xs">chat.enabled</code> in the Helm chart.</p></Notice>;
  if (!available && !threads.loaded) return <Notice title="Chat isn't available right now"><p>{status.reason}</p><p>This page tries again by itself.</p></Notice>;
  if (!threads.loaded || instancesLoading) return <p className="py-20 text-center text-sm text-muted-foreground">Loading…</p>;

  const listOnly = !selectedKey;
  const questionDetail = question ? { ...question, kind: "question", agentName: question.agentName || selected?.agentName } : null;
  const convDetail = routeConversation ? { ...detailState, conversation: detailState.conversation, items: detailState.items, kind: "conversation" } : questionDetail;
  const hasAny = allThreads.length > 0;
  const body = !hasAny && !threads.next
    ? <EmptyNotice state={chatEmptyState({ agentsWithChat: chatAgents.length, hasQuestions: false, agentFilter: agent })} onNavigate={onNavigate} />
    : <div className="flex min-h-0 flex-1 overflow-hidden">
      <div className={`${listOnly || visiblePane.current === "list" ? "flex" : "hidden"} min-h-0 w-full md:flex md:w-auto`}>
        <ChatList state={threads} agents={agents.map(({ id, name }) => ({ id, name }))} selectedKey={selectedKey} onSelect={openThread} onNew={() => setNewOpen(true)} onAgentChange={(id) => onNavigate(id ? { type: "chat", agent: id } : { type: "chat" })} onLoadMore={loadMore} loadingMore={loadingMore} telegramAction={telegramAction} />
      </div>
      <div className={`${selectedKey && visiblePane.current === "conversation" ? "flex" : "hidden"} min-h-0 min-w-0 flex-1 md:flex`}>
        <ChatConversation detail={convDetail} state={composer} agent={agentStatus} draft={draft} onDraft={(text) => composer.draftKey && setDrafts((current) => setDraft(current, composer.draftKey, text))} onSend={send} onAnswer={send} onDismiss={() => setDismissQuestion(question)} onBack={backToList} onNew={() => setNewOpen(true)} onLoadOlder={loadOlder} loadingOlder={loadingOlder} onShowOutput={showOutput} outputByRun={output} outputLoading={outputLoading} onResend={resend} onCancelMessage={cancelMessage} dismissible={!!question && question.status === "open" && question.kind !== "note"} errors={{ action: actionError || detailState.error || questionError }} />
      </div>
    </div>;

  return <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
    <PageHeader title="Chat" subtitle={<>Your agents ask you here, and you can give them work. <a href={DOCS.chatPage} target="_blank" rel="noopener" className="text-xs text-accent hover:underline">Documentation</a></>} actions={<>
      <AskHelperControl isAdmin={isAdmin} onCreateHelper={onCreateHelper} placeID="chat/page" conversationKey="chat-page" values={helperValues} />
      <div className="w-48"><Select value={agent || ALL_AGENTS} onValueChange={(id) => onNavigate(id === ALL_AGENTS ? { type: "chat" } : { type: "chat", agent: id })}><SelectTrigger className="min-h-10" aria-label="Agent"><SelectValue /></SelectTrigger><SelectContent><SelectItem value={ALL_AGENTS}>All agents</SelectItem>{agents.map((entry) => <SelectItem key={entry.id} value={entry.id}>{entry.name}</SelectItem>)}</SelectContent></Select></div>
      {telegramAction}
    </>} />
    <p className="sr-only" aria-live="polite">{threads.announcement}</p>
    {threads.error && <p role="alert" className="mb-2 rounded border border-destructive/50 p-2 text-sm text-destructive">{threads.error}</p>}
    {offer === "ask-admin" && <p className="mb-2 text-xs text-muted-foreground">To answer in Telegram, ask an administrator to add a bot under Settings, Chat.</p>}
    <div className="min-h-0 flex-1">{body}</div>
    {telegram && telegramOpen && <TelegramConnectDialog channel={telegram} onChannel={setTelegram} onClose={() => setTelegramOpen(false)} />}
    <NewConversationDialog open={newOpen} agents={agents} onClose={() => setNewOpen(false)} onCreate={createConversation} />
    <ConfirmDialog open={!!dismissQuestion} onOpenChange={(open) => !open && setDismissQuestion(null)} title={dismissQuestion ? `Dismiss question ${dismissQuestion.id}?` : ""} description="The agent won't get an answer to it." confirmLabel="Dismiss" onConfirm={dismiss} />
  </div>;
}
