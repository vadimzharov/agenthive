import React, { useCallback, useEffect, useReducer, useRef, useState } from "react";
import { MessageSquare } from "lucide-react";
import { api } from "../../lib/api.js";
import { answerDraft, chatAgents, conversationComposer, conversationReducer, createConversationState, oldestItemId, questionComposer, setDraft, unsentAnswers } from "../../lib/chatConversation.js";
import { PAGE_SIZE, createThreadsState, findThread, threadsReducer } from "../../lib/chatThreads.js";
import { cn } from "../../lib/utils.js";
import { Button } from "../ui/button.jsx";
import { ConfirmDialog } from "../ui/confirm-dialog.jsx";
import { ChatDetail } from "./ChatDetail.jsx";
import { ChatList } from "./ChatList.jsx";
import { NewConversationDialog } from "./NewConversationDialog.jsx";

const LIST_MS = 5000;
const ACTIVE_MS = 3000; // an entry with something going on
const IDLE_MS = 15000;

async function fetchThreads({ agent, team, before }) {
  const filter = (thread) => (!agent || thread.agentId === agent || thread.between?.from?.agentId === agent || thread.between?.to?.agentId === agent) && (!team || thread.between?.teamId === team);
  let page = await api.getChatThreads({ agent: team || agent ? "" : agent, before, limit: PAGE_SIZE });
  if (!team && !agent) return page;
  const waiting = [], recent = [];
  while (true) {
    waiting.push(...(page.waiting || []).filter(filter));
    recent.push(...(page.recent || []).filter(filter));
    if (waiting.length + recent.length >= PAGE_SIZE || !page.next) break;
    page = await api.getChatThreads({ before: page.next, limit: PAGE_SIZE });
  }
  const waitingPage = waiting.slice(0, PAGE_SIZE);
  return { waiting: waitingPage, recent: recent.slice(0, Math.max(0, PAGE_SIZE - waitingPage.length)), next: page.next || "" };
}

// Repeats an async function while the browser tab is visible. The next call
// waits for the last one, then for the time it returned.
function usePoll(fn, enabled) {
  useEffect(() => {
    if (!enabled) return undefined;
    let stopped = false;
    let timer;
    const loop = async () => {
      const wait = document.visibilityState === "visible" ? await fn() : ACTIVE_MS;
      if (!stopped) timer = setTimeout(loop, wait);
    };
    loop();
    return () => { stopped = true; clearTimeout(timer); };
  }, [fn, enabled]);
}

// The list and the open entry, for the Chat page and the Chat tab of an agent.
//
// agent         agent ID of the filter, "" for all
// single        the list has only this agent: no filter
// conversation  ID of the open entry, one of both or none
// question
// onOpen({conversation | question}), onOpen({}) goes back to the list
export function ChatPanel({ agent = "", team = "", single = false, conversation = "", question = "", onOpen, onAgentChange, onTeamClear, instances, user, authMode, available, reason, onChanged, onNavigate, help, footer, empty }) {
  const [threads, dispatchThreads] = useReducer(threadsReducer, agent, createThreadsState);
  const [detail, dispatchDetail] = useReducer(conversationReducer, undefined, createConversationState);
  const [askedState, setAsked] = useState(null); // the open question or note
  const [drafts, setDrafts] = useState({});
  const [newText, setNewText] = useState("");
  const [newOpen, setNewOpen] = useState(false);
  const [newAgentId, setNewAgentId] = useState("");
  const [dismissing, setDismissing] = useState(null);
  const [deleting, setDeleting] = useState(false);
  const [stopping, setStopping] = useState(false);
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(""); // "more" or "older"
  const [error, setError] = useState("");
  const [outputs, setOutputs] = useState({}); // run ID → {text, open, loading, error}
  const threadsRef = useRef(threads);
  threadsRef.current = threads;
  const detailRef = useRef(detail);
  detailRef.current = detail;
  const entryKey = conversation ? `conversation-${conversation}` : question ? `question-${question}` : "";
  const opened = detail.key === entryKey;
  const asked = opened ? askedState : null;
  const keyRef = useRef(entryKey);
  keyRef.current = entryKey;

  useEffect(() => {
    if (threadsRef.current.agent !== agent || threadsRef.current.team !== team) dispatchThreads({ type: "show", agent, team });
  }, [agent, team]);

  useEffect(() => {
    dispatchDetail({ type: "open", key: entryKey });
    setAsked(null);
    setError("");
    setOutputs({});
  }, [entryKey]);

  const refreshList = useCallback(async () => {
    const { gen, rev, agent: filter, team: teamFilter } = threadsRef.current;
    try {
      const page = await fetchThreads({ agent: filter, team: teamFilter });
      dispatchThreads({ type: "page", gen, rev, page });
    } catch (err) {
      dispatchThreads({ type: "failed", gen, error: `Couldn't load the list: ${err.message}` });
    }
    return LIST_MS;
  }, [threads.gen]); // eslint-disable-line react-hooks/exhaustive-deps -- a new filter loads at once
  usePoll(refreshList, available);

  const mergeOutput = useCallback((id, change) => setOutputs((all) => ({ ...all, [id]: { ...all[id], ...change } })), []);

  const refreshEntry = useCallback(async () => {
    const current = () => keyRef.current === entryKey;
    if (question) {
      try {
        const q = await api.getChatQuestion(question);
        if (current()) setAsked(q);
        return q.status === "open" || q.delivery === "pending" ? ACTIVE_MS : IDLE_MS;
      } catch (err) {
        if (current()) setError(err.status === 404 ? "This entry doesn't exist anymore." : `Couldn't load it: ${err.message}`);
        return IDLE_MS;
      }
    }
    const { gen, rev } = detailRef.current;
    try {
      const page = await api.getChatConversation(conversation);
      dispatchDetail({ type: "page", gen, rev, detail: page });
      if (page.run && current()) {
        // The log is only decoration: without it, the page still works.
        const log = await api.getChatRunOutput(page.run.id).catch(() => null);
        if (log && current()) mergeOutput(page.run.id, { text: log.output });
      }
      return ["done", "failed", "rejected"].includes(page.state) ? IDLE_MS : ACTIVE_MS;
    } catch (err) {
      dispatchDetail({ type: "failed", gen, error: err.status === 404 ? "This conversation doesn't exist anymore." : `Couldn't load the conversation: ${err.message}` });
      return IDLE_MS;
    }
  }, [entryKey, conversation, question, mergeOutput]);

  // The list notices a change first when the open entry was idle.
  const thread = findThread(threads, entryKey);
  const [wake, setWake] = useState(0);
  const changedAt = thread ? `${thread.state} ${thread.updatedAt}` : "";
  const pollEntry = useCallback(() => refreshEntry(), [refreshEntry, changedAt, wake]); // eslint-disable-line react-hooks/exhaustive-deps
  usePoll(pollEntry, available && !!entryKey && opened);

  const refreshAll = () => { setWake((n) => n + 1); refreshList(); onChanged?.(); };

  // Runs one request for the open entry, with its error shown above the text
  // field. The typed text stays until the request succeeded.
  async function act(request) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await request();
    } catch (err) {
      if (keyRef.current === entryKey) setError(err.message);
    } finally {
      setBusy(false);
      refreshAll();
    }
  }

  const agents = chatAgents(instances, [...threads.waiting, ...threads.recent], user, authMode);
  const state = conversation && opened ? detail : null;
  const agentId = state?.conversation?.agentId || asked?.agentId || thread?.agentId || agent;
  const entryAgent = agents.find((a) => a.id === agentId) || null;
  const composer = asked ? questionComposer(asked) : state?.conversation ? conversationComposer(state, entryAgent || { exists: false }) : { mode: "none", title: "" };
  const draft = drafts[composer.draftKey] || "";
  const unsent = unsentAnswers(asked ? [{ kind: "question", question: asked }] : state?.items || [], drafts);
  const writeDraft = (key, text) => setDrafts((d) => setDraft(d, key, text));

  const actions = {
    back: () => onOpen({}),
    startNew: (id = agentId) => { setNewAgentId(id || ""); setNewOpen(true); },
    openAgent: (tab) => onNavigate({ type: "agent", id: agentId, tab }),
    startAgent: () => act(() => api.startInstance(agentId)),
    draft: (text) => writeDraft(composer.draftKey, text),
    discard: (id) => writeDraft(answerDraft(id), ""),
    dismiss: setDismissing,
    remove: () => setDeleting(true),
    redeliver: (id) => act(async () => setAsked(await api.redeliverChatQuestion(id))),
    stop: (id) => act(() => api.stopChatRun(id)),
    cancel: (id) => act(() => api.deleteChatMessage(id)),
    resend: (id) => act(() => api.resendChatMessage(id)),
    send: () => {
      const text = draft.trim();
      const { mode, draftKey, question: q } = composer;
      if (!text || !["answer", "message"].includes(mode)) return;
      act(async () => {
        if (mode === "answer") {
          try {
            const answered = await api.answerChatQuestion(q.id, text);
            if (asked) setAsked(answered);
          } catch (err) {
            // The typed text is shown below the answer that counted.
            if (err.status !== 409 || !err.body?.question) throw err;
            if (asked) setAsked(err.body.question);
            return;
          }
        } else {
          dispatchDetail({ type: "item", gen: detailRef.current.gen, item: await api.sendChatMessage(conversation, text) });
        }
        writeDraft(draftKey, "");
      });
    },
    output: async (id) => {
      if (outputs[id]?.open) { mergeOutput(id, { open: false }); return; }
      mergeOutput(id, { loading: true, error: "" });
      try {
        mergeOutput(id, { loading: false, open: true, text: (await api.getChatRunOutput(id)).output });
      } catch (err) {
        mergeOutput(id, { loading: false, open: true, error: err.message });
      }
    },
    loadOlder: async () => {
      const before = oldestItemId(detailRef.current);
      const { gen } = detailRef.current;
      setLoading("older");
      try {
        dispatchDetail({ type: "older", gen, before, detail: await api.getChatConversation(conversation, { before }) });
      } catch (err) {
        dispatchDetail({ type: "failed", gen, error: `Couldn't load older entries: ${err.message}` });
      } finally {
        setLoading("");
      }
    },
    // Pause, continue, stop a conversation between two agents (#1336 part E)
    pause: () => act(() => api.pauseChatConversation(conversation)),
    continue: () => act(() => api.continueChatConversation(conversation)),
    stopConversation: () => setStopping(true),
    openBetween: (id) => onOpen({ conversation: String(id) }),
  };

  async function loadMore() {
    const { gen, next: before, agent: filter, team: teamFilter } = threadsRef.current;
    setLoading("more");
    try {
      dispatchThreads({ type: "older", gen, before, page: await fetchThreads({ agent: filter, team: teamFilter, before }) });
    } catch (err) {
      dispatchThreads({ type: "failed", gen, error: `Couldn't load more: ${err.message}` });
    } finally {
      setLoading("");
    }
  }

  async function create(id, text) {
    const { conversation: created } = await api.createChatConversation({ agentId: id, text });
    dispatchThreads({ type: "changed", thread: { kind: "conversation", ...created } });
    setNewOpen(false);
    setNewText("");
    onOpen({ conversation: String(created.id) });
  }

  if (!threads.loaded) return <p className="flex-1 px-4 py-20 text-center text-sm text-muted-foreground">{!available ? `Chat isn't available right now: ${reason}` : threads.error || "Loading…"}</p>;
  const canStart = agents.some((a) => a.exists && a.hasChat && (!single || a.id === agent));
  const listError = available ? threads.error : `Chat isn't available right now: ${reason}`;
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <p className="sr-only" aria-live="polite">{threads.announcement}</p>
      {listError && <p role="alert" className="border-b border-destructive/50 px-4 py-2 text-sm text-destructive">{listError}</p>}
      <div className="flex min-h-0 flex-1">
        <div className={cn("min-h-0 w-full md:flex md:w-auto", entryKey ? "hidden" : "flex")}>
          <ChatList
            state={threads} selectedKey={entryKey} agents={single ? [] : agents.filter((a) => a.hasChat || !a.exists || a.id === agent || [...threads.waiting, ...threads.recent].some((t) => t.agentId === a.id || t.between?.from?.agentId === a.id || t.between?.to?.agentId === a.id))}
            onSelect={(t) => onOpen(t.kind === "conversation" ? { conversation: String(t.id) } : { question: String(t.id) })}
            onNew={() => setNewOpen(true)} canStart={canStart} onAgentChange={onAgentChange} team={team} onTeamClear={onTeamClear}
            onLoadMore={loadMore} loadingMore={loading === "more"} help={help} footer={footer} empty={empty}
          />
        </div>
        <div className={cn("min-h-0 min-w-0 flex-1 md:flex", entryKey ? "flex" : "hidden")}>
          {entryKey ? (
            <ChatDetail
              entryKey={entryKey} state={state} question={asked} agent={entryAgent} me={user?.subject} composer={composer} draft={draft} unsent={unsent}
              outputs={outputs} busy={busy} error={error || (state ? detail.error : "")} loadingOlder={loading === "older"} actions={actions}
            />
          ) : (
            <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center text-sm text-muted-foreground">
              <MessageSquare className="h-10 w-10" aria-hidden="true" />
              <p>Choose an entry from the list, or give an agent something to do.</p>
              {canStart && <Button type="button" variant="secondary" className="min-h-10" onClick={() => setNewOpen(true)}>New conversation</Button>}
            </div>
          )}
        </div>
      </div>
      <NewConversationDialog open={newOpen} agents={single ? agents.filter((a) => a.id === agent) : agents} agentId={newAgentId || agentId} text={newText} onText={setNewText} onClose={() => setNewOpen(false)} onCreate={create} />
      <ConfirmDialog
        open={!!dismissing} onOpenChange={(open) => !open && setDismissing(null)} title={dismissing ? `Dismiss question ${dismissing.id}?` : ""}
        description="The agent won't get an answer to it." confirmLabel="Dismiss"
        onConfirm={async () => { const q = await api.dismissChatQuestion(dismissing.id); if (asked) setAsked(q); refreshAll(); }}
      />
      <ConfirmDialog
        open={deleting} onOpenChange={setDeleting} title="Delete this conversation?"
        description="It's removed for good, with the output of its runs. The agent and its files stay as they are."
        onConfirm={async () => { await api.deleteChatConversation(conversation); dispatchThreads({ type: "deleted", key: entryKey }); onOpen({}); onChanged?.(); }}
      />
      <ConfirmDialog
        open={stopping} onOpenChange={setStopping} title="Stop this conversation?"
        description="The agent that waits is told and gets no answer. The other agent's run is cancelled." destructive
        confirmLabel="Stop"
        onConfirm={async () => { await api.stopChatConversation(conversation); refreshAll(); }}
      />
    </div>
  );
}
