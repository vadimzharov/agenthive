import React, { useCallback, useEffect, useRef, useReducer, useState } from "react";
import { api } from "../lib/api.js";
import { cn, formatRelativeTime } from "../lib/utils.js";
import { deliveryLabel, channelLabel, chatReducer, createChatState } from "../lib/chat.js";
import { ownerLabel } from "../lib/owner.js";
import { Button } from "./ui/button.jsx";
import { Textarea } from "./ui/input.jsx";
import { ConfirmDialog } from "./ui/confirm-dialog.jsx";
import { PageHeader } from "./ui/PageHeader.jsx";
import { Select, SelectTrigger, SelectValue, SelectContent, SelectItem } from "./ui/select.jsx";
import { MessageSquare, Send, XCircle, RefreshCw } from "lucide-react";

// Views: "open" (Waiting for you) or "all" (All).
const VIEWS = [
  { id: "open", label: "Waiting for you" },
  { id: "all", label: "All" },
];

export function ChatPage({ onNavigate, initialAgentId, instances, chatStatus, onChatCountChange }) {
  const [agentFilter, setAgentFilter] = useState(initialAgentId || "all");
  const [answers, setAnswers] = useState({}); // id → text draft (survives refresh)
  const [sending, setSending] = useState({}); // id → true while sending
  const [sendErrors, setSendErrors] = useState({}); // id → error message
  const [dismissId, setDismissId] = useState(null);
  const [dismissError, setDismissError] = useState("");
  const [redeliverErrors, setRedeliverErrors] = useState({}); // id → error
  const [loadMoreState, setLoadMoreState] = useState(false);
  const [agents, setAgents] = useState([]);
  const textareaRefs = useRef({});
  const announcementTimer = useRef(null);

  const [state, dispatch] = useReducer(chatReducer, null, () =>
    createChatState("open")
  );

  // Track the requestId used for the last fetch, to ignore stale responses.
  const fetchRequestId = useRef(0);

  // Build agents list from loaded questions + instances prop.
  const buildAgents = useCallback((questions) => {
    const fromQuestions = (questions || [])
      .map((q) => ({ id: q.agentId, name: q.agentName }))
      .filter(Boolean);
    // Also include agents from the instances list so the picker works
    // even before questions load (review item 1).
    const fromInstances = (instances || [])
      .map((inst) => ({ id: inst.spec.id, name: inst.spec.name }))
      .filter(Boolean);
    const all = [...fromQuestions, ...fromInstances];
    const map = new Map();
    for (const a of all) {
      if (!map.has(a.id)) map.set(a.id, a);
    }
    return Array.from(map.values());
  }, [instances]);

  // Fetch questions (initial load or refresh).
  const fetchQuestions = useCallback(async (isRefresh) => {
    fetchRequestId.current += 1;
    const currentRequestId = fetchRequestId.current;

    const params = {};
    if (state.view === "open") params.status = "open";
    if (agentFilter && agentFilter !== "all") params.agent = agentFilter;
    params.limit = 50;

    try {
      const data = await api.getChatQuestions(params);
      const newQuestions = data.questions || [];
      const more = !!data.more;

      // Ignore stale response (review item 6).
      if (currentRequestId !== fetchRequestId.current) return;

      // Build agents list from the response.
      setAgents((prev) => {
        const map = new Map(prev.map((a) => [a.id, a]));
        for (const a of buildAgents(newQuestions)) map.set(a.id, a);
        return Array.from(map.values());
      });

      if (isRefresh) {
        dispatch({ type: "REFRESH", questions: newQuestions, more });
      } else {
        dispatch({ type: "INIT_LOAD", questions: newQuestions, more });
      }
    } catch (err) {
      if (currentRequestId !== fetchRequestId.current) return;
      const msg = err.message || "Could not load questions.";
      if (isRefresh) {
        // Refresh errors are non-fatal; just show above the list.
        dispatch({ type: "REFRESH", questions: [], more: false });
        dispatch({ type: "INIT_LOAD_ERROR", error: msg });
      } else {
        dispatch({ type: "INIT_LOAD_ERROR", error: msg });
      }
    }
  }, [state.view, agentFilter, buildAgents]);

  // Initial load.
  useEffect(() => {
    fetchQuestions(false);
  }, [fetchQuestions]);

  // Poll every 5 seconds while the tab is visible (review item 6: preserves focus/scroll).
  useEffect(() => {
    let cancelled = false;
    let timer = setInterval(() => {
      if (document.visibilityState === "visible" && !cancelled) {
        fetchQuestions(true);
      }
    }, 5000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [fetchQuestions]);

  // Announce new questions to screen readers (review item 12).
  useEffect(() => {
    if (!state.newAnnouncement) return;
    if (announcementTimer.current) clearTimeout(announcementTimer.current);
    announcementTimer.current = setTimeout(() => {
      dispatch({ type: "CLEAR_ANNOUNCEMENT" });
    }, 5000);
    return () => {
      if (announcementTimer.current) clearTimeout(announcementTimer.current);
    };
  }, [state.newAnnouncement]);

  // Notify parent of chat count changes (review item 11).
  const refreshChatCount = useCallback(() => {
    api.getChatStatus()
      .then((data) => {
        onChatCountChange?.(data.openQuestions || 0);
      })
      .catch(() => {});
  }, [onChatCountChange]);

  // Handle answer submission (review items 7, 8).
  const handleAnswer = async (questionId) => {
    const text = answers[questionId] || "";
    if (!text.trim()) return;
    setSending((prev) => ({ ...prev, [questionId]: true }));
    setSendErrors((prev) => { const n = { ...prev }; delete n[questionId]; return n; });
    try {
      await api.answerChatQuestion(questionId, text.trim());
      // Optimistically update.
      dispatch({
        type: "ANSWERED_LOCALLY",
        questionId,
        answer: { text: text.trim(), by: "web", channel: "web", at: new Date().toISOString() },
      });
      setAnswers((prev) => { const n = { ...prev }; delete n[questionId]; return n; });
      refreshChatCount();
    } catch (err) {
      if (err.status === 409) {
        // Review item 7: err.body.question has the winning answer.
        const winningAnswer = err.body?.question?.answer || { text: "Another answer was submitted first." };
        dispatch({
          type: "ANSWER_CONFLICT",
          questionId,
          winningAnswer,
        });
        // Keep the typed text visible for the user to copy (review item 3).
      } else {
        // Review item 8: show the error at the card level.
        setSendErrors((prev) => ({ ...prev, [questionId]: err.message || "Failed to send answer." }));
        // Keep the text so the user can retry (review item 8).
      }
    } finally {
      setSending((prev) => { const n = { ...prev }; delete n[questionId]; return n; });
    }
  };

  // Handle dismiss (review item 8: error in dialog, not below list).
  const handleDismiss = async () => {
    if (!dismissId) return;
    try {
      await api.dismissChatQuestion(dismissId);
      dispatch({ type: "DISMISSED_LOCALLY", questionId: dismissId });
      setDismissId(null);
      setDismissError("");
      refreshChatCount();
    } catch (err) {
      // Show error inside the dialog.
      setDismissError(err.message || "Failed to dismiss.");
    }
  };

  // Handle redeliver (review item 8).
  const handleRedeliver = async (questionId) => {
    setRedeliverErrors((prev) => { const n = { ...prev }; delete n[questionId]; return n; });
    try {
      await api.redeliverChatQuestion(questionId);
    } catch (err) {
      setRedeliverErrors((prev) => ({ ...prev, [questionId]: err.message || "Failed to redeliver." }));
    }
  };

  // Handle key press in textarea.
  const handleKeyDown = (e, questionId) => {
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
      e.preventDefault();
      handleAnswer(questionId);
    }
  };

  // Handle view change (review item 6: resets state, increments requestId).
  const handleViewChange = (newView) => {
    dispatch({ type: "VIEW_CHANGED", view: newView });
  };

  // Handle agent filter change (review items 1, 10).
  const handleAgentChange = (newAgent) => {
    setAgentFilter(newAgent);
    dispatch({ type: "VIEW_CHANGED", view: state.view });
  };

  // Handle load more (review item 4).
  const handleLoadMore = async () => {
    setLoadMoreState(true);
    const params = {};
    if (agentFilter && agentFilter !== "all") params.agent = agentFilter;
    if (state.serverMinId != null) params.before = state.serverMinId;
    params.limit = 50;
    try {
      const data = await api.getChatQuestions(params);
      const newQuestions = data.questions || [];
      dispatch({ type: "LOAD_MORE", questions: newQuestions, more: !!data.more });
      setAgents((prev) => {
        const map = new Map(prev.map((a) => [a.id, a]));
        for (const a of buildAgents(newQuestions)) map.set(a.id, a);
        return Array.from(map.values());
      });
    } catch (err) {
      dispatch({ type: "LOAD_MORE_ERROR", error: err.message || "Could not load more." });
    } finally {
      setLoadMoreState(false);
    }
  };

  // Chat status from App.jsx (review item 11: single source of truth).
  const isEnabled = chatStatus?.enabled;
  const isAvailable = chatStatus?.available;
  const unavailableReason = chatStatus?.reason;

  // Unavailable / not-enabled state (review item 9).
  if (isEnabled === false) {
    return (
      <div className="max-w-3xl mx-auto">
        <PageHeader title="Chat" />
        <div className="flex flex-col items-center justify-center py-20 text-center">
          <MessageSquare className="h-12 w-12 text-muted-foreground mb-4" />
          <h3 className="text-lg font-medium mb-2">Chat is not available</h3>
          {unavailableReason && <p className="text-sm text-muted-foreground">{unavailableReason}</p>}
          <p className="text-sm text-muted-foreground mt-2">
            Chat is turned on with <code className="text-xs bg-muted px-1 py-0.5 rounded">chat.enabled</code> in the Helm chart.
          </p>
        </div>
      </div>
    );
  }

  if (isEnabled === null) {
    return (
      <div className="max-w-3xl mx-auto">
        <PageHeader title="Chat" />
        <div className="flex items-center justify-center py-20">
          <p className="text-sm text-muted-foreground">Loading chat…</p>
        </div>
      </div>
    );
  }

  // Enabled but not available (review item 9: show reason, auto-retry).
  if (!isAvailable) {
    return (
      <div className="max-w-3xl mx-auto">
        <PageHeader title="Chat" />
        <div className="flex flex-col items-center justify-center py-20 text-center">
          <MessageSquare className="h-12 w-12 text-amber-400 mb-4" />
          <h3 className="text-lg font-medium mb-2">Chat service is temporarily unavailable</h3>
          {unavailableReason && <p className="text-sm text-muted-foreground">{unavailableReason}</p>}
          <p className="text-sm text-muted-foreground mt-2">The page will retry automatically.</p>
        </div>
      </div>
    );
  }

  return (
    <div className="max-w-3xl mx-auto">
      <PageHeader
        title="Chat"
        actions={
          <>
            {/* View toggle (review item 13: aria-pressed) */}
            <div className="flex rounded-md border border-border overflow-hidden" role="group" aria-label="Question view">
              {VIEWS.map((v) => (
                <button
                  key={v.id}
                  type="button"
                  onClick={() => handleViewChange(v.id)}
                  aria-pressed={state.view === v.id ? "true" : "false"}
                  className={cn(
                    "px-3 py-2 text-sm transition-colors min-h-[40px]",
                    state.view === v.id
                      ? "bg-accent/10 text-accent font-medium"
                      : "text-muted-foreground hover:bg-muted hover:text-foreground"
                  )}
                >
                  {v.label}
                </button>
              ))}
            </div>
            {/* Agent filter (review item 1: use "all" value, not empty string) */}
            <div className="w-48">
              <Select value={agentFilter} onValueChange={handleAgentChange}>
                <SelectTrigger className="min-h-[40px]">
                  <SelectValue placeholder="All agents" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">All agents</SelectItem>
                  {agents.map((a) => (
                    <SelectItem key={a.id} value={a.id}>{a.name}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </>
        }
      />

      {/* Screen reader announcement (review item 12: single hidden line) */}
      <p className="sr-only" aria-live="polite">{state.newAnnouncement || ""}</p>

      {/* Loading error (review item 8) */}
      {state.loadingError && (
        <div className="mb-4 rounded-md border border-destructive/30 bg-destructive/5 p-3">
          <p className="text-sm text-destructive">{state.loadingError}</p>
        </div>
      )}

      {/* Questions list */}
      {state.questions.length === 0 && state.loaded ? (
        <div className="flex flex-col items-center justify-center py-20 text-center">
          <MessageSquare className="h-12 w-12 text-muted-foreground mb-4" />
          <h3 className="text-lg font-medium mb-2">
            {state.view === "open" ? "No questions are waiting for you." : "No questions yet."}
          </h3>
          {state.view === "all" && <p className="text-sm text-muted-foreground">Questions from your agents will appear here.</p>}
        </div>
      ) : (
        <div className="space-y-4">
          {state.questions.map((q) => (
            <QuestionCard
              key={q.id}
              question={q}
              answerDraft={answers[q.id] || ""}
              onAnswerDraftChange={(text) => setAnswers((prev) => ({ ...prev, [q.id]: text }))}
              onSendAnswer={() => handleAnswer(q.id)}
              sending={sending[q.id]}
              sendError={sendErrors[q.id]}
              onDismiss={() => { setDismissId(q.id); setDismissError(""); }}
              onRedeliver={() => handleRedeliver(q.id)}
              redeliverError={redeliverErrors[q.id]}
              onNavigate={onNavigate}
              onKeyDown={handleKeyDown}
              textareaRef={(el) => { textareaRefs.current[q.id] = el; }}
            />
          ))}
          {/* Load more button (review item 4: only show when server says more) */}
          {state.serverMore && state.questions.length > 0 && (
            <div className="flex justify-center">
              <Button
                variant="secondary"
                onClick={handleLoadMore}
                disabled={loadMoreState}
                className="text-sm min-h-[40px]"
              >
                {loadMoreState ? "Loading…" : "Load more"}
              </Button>
            </div>
          )}
        </div>
      )}

      {/* Dismiss confirmation dialog (review item 8: error inside dialog) */}
      <ConfirmDialog
        open={dismissId !== null}
        onOpenChange={(open) => { if (!open) { setDismissId(null); setDismissError(""); } }}
        title="Dismiss question"
        description={dismissError || "The agent won't receive an answer. Are you sure?"}
        confirmLabel="Dismiss"
        destructive
        onConfirm={handleDismiss}
      />
    </div>
  );
}

// Individual question card
function QuestionCard({
  question,
  answerDraft,
  onAnswerDraftChange,
  onSendAnswer,
  sending,
  sendError,
  onDismiss,
  onRedeliver,
  redeliverError,
  onNavigate,
  onKeyDown,
  textareaRef,
}) {
  const { id, kind, agentName, agentId, text, status, answer, delivery, detail, createdAt, waiting, parked, conflict } = question;
  const isNote = kind === "note" || status === "note";
  const isOpen = status === "open";
  const isAnswered = status === "answered";
  const isClosed = status === "closed";

  return (
    <div
      className="rounded-lg border border-border bg-card p-4 space-y-3"
      role="article"
      aria-label={`${isNote ? "Note" : "Question"} ${id} from ${agentName}`}
    >
      {/* Header: number, agent, time */}
      <div className="flex items-center gap-2 flex-wrap">
        <span className="inline-flex items-center justify-center h-6 w-6 rounded-full bg-muted text-xs font-mono font-medium">
          {id}
        </span>
        <button
          type="button"
          onClick={() => onNavigate({ type: "agent", id: agentId, tab: "terminal" })}
          className="text-sm font-medium text-accent hover:underline"
        >
          {agentName}
        </button>
        <span className="text-xs text-muted-foreground">
          {formatRelativeTime(createdAt)}
        </span>
        {waiting && (
          <span className="text-xs text-amber-400" title="Agent is waiting for an answer">
            ⏳ Waiting
          </span>
        )}
        {parked && !waiting && (
          <span className="text-xs text-muted-foreground" title="Agent ended its turn">
            Parked
          </span>
        )}
      </div>

      {/* Question text */}
      <div className="text-sm whitespace-pre-wrap font-mono bg-muted/30 rounded-md p-3">
        {text}
      </div>

      {/* Status-specific content */}
      {isOpen && !isNote && (
        <div className="space-y-2">
          <Textarea
            ref={textareaRef}
            value={answerDraft}
            onChange={(e) => onAnswerDraftChange(e.target.value)}
            onKeyDown={(e) => onKeyDown(e, id)}
            placeholder="Type your answer… (Ctrl+Enter to send)"
            className="min-h-[80px] resize-y"
            aria-label="Answer"
          />
          {/* Send error (review item 8) */}
          {sendError && (
            <p className="text-xs text-destructive">{sendError}</p>
          )}
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              onClick={onSendAnswer}
              disabled={sending || !answerDraft.trim()}
              className="gap-1.5 min-h-[40px]"
            >
              <Send className="h-3.5 w-3.5" />
              {sending ? "Sending…" : "Send answer"}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={onDismiss}
              className="gap-1.5 text-muted-foreground min-h-[40px]"
            >
              <XCircle className="h-3.5 w-3.5" />
              Dismiss
            </Button>
          </div>
        </div>
      )}

      {isAnswered && answer && (
        <div className="space-y-2">
          {conflict && (
            <div className="rounded-md border border-amber-500/30 bg-amber-950/30 p-3">
              <p className="text-sm font-medium text-amber-300 mb-1">This question was answered before you could.</p>
              <p className="text-xs text-muted-foreground mb-1">The answer that counted:</p>
            </div>
          )}
          <div className="text-xs text-muted-foreground space-x-2">
            {/* Review item 14: use ownerLabel for the answerer */}
            <span>Answered by <strong className="text-foreground">{ownerLabel(answer.by)}</strong></span>
            <span>via <strong className="text-foreground">{channelLabel(answer.channel)}</strong></span>
            <span>{formatRelativeTime(answer.at)}</span>
          </div>
          <div className="text-sm whitespace-pre-wrap font-mono bg-muted/30 rounded-md p-3">
            {answer.text}
          </div>
          {/* Delivery status */}
          {delivery && delivery !== "none" && (
            <div className="flex items-center gap-2">
              {delivery === "delivered" && (
                <span className="text-xs text-emerald-400">✓ {deliveryLabel(delivery)}</span>
              )}
              {delivery === "pending" && (
                <span className="text-xs text-amber-400">⏳ {deliveryLabel(delivery, detail)}</span>
              )}
              {delivery === "failed" && (
                <div className="flex items-center gap-2">
                  <span className="text-xs text-destructive">✗ {deliveryLabel(delivery, detail)}</span>
                  <Button size="sm" variant="ghost" onClick={onRedeliver} className="gap-1 min-h-[40px] px-2 text-xs">
                    <RefreshCw className="h-3 w-3" />
                    Try again
                  </Button>
                  {redeliverError && (
                    <span className="text-xs text-destructive">{redeliverError}</span>
                  )}
                </div>
              )}
            </div>
          )}
        </div>
      )}

      {isClosed && (
        <div className="text-xs text-muted-foreground">
          Dismissed — the agent won't receive an answer.
        </div>
      )}

      {isNote && (
        <div className="text-xs text-muted-foreground">
          Note from the agent — no answer needed.
        </div>
      )}
    </div>
  );
}
