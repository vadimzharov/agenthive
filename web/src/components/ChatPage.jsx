import React, { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../lib/api.js";
import { cn, formatRelativeTime } from "../lib/utils.js";
import { mergeRefresh, deliveryLabel, channelLabel } from "../lib/chat.js";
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

export function ChatPage({ onNavigate, initialAgentId }) {
  const [view, setView] = useState("open");
  const [questions, setQuestions] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [chatStatus, setChatStatus] = useState(null);
  const [agentFilter, setAgentFilter] = useState(initialAgentId || "");
  const [answers, setAnswers] = useState({}); // id → text draft
  const [sending, setSending] = useState({}); // id → true while sending
  const [dismissId, setDismissId] = useState(null);
  const [dismissError, setDismissError] = useState("");
  const [alreadyAnswered, setAlreadyAnswered] = useState(null); // { questionId, winningAnswer }
  const [loadMore, setLoadMore] = useState(false);
  const [agents, setAgents] = useState([]);
  const textareaRefs = useRef({}); // id → textarea element ref

  // Chat status for availability check
  useEffect(() => {
    let cancelled = false;
    api.getChatStatus()
      .then((data) => {
        if (!cancelled) setChatStatus(data);
      })
      .catch(() => {
        if (!cancelled) setChatStatus({ enabled: false, available: false, reason: "Chat service unavailable" });
      });
    return () => { cancelled = true; };
  }, []);

  // Fetch questions
  const fetchQuestions = useCallback(async () => {
    const params = {};
    if (view === "open") params.status = "open";
    if (agentFilter) params.agent = agentFilter;
    if (loadMore) params.limit = 100;
    else params.limit = 50;

    try {
      const data = await api.getChatQuestions(params);
      const newQuestions = data.questions || [];
      setQuestions((prev) => {
        if (prev.length === 0) return newQuestions;
        return mergeRefresh(prev, newQuestions);
      });
      // Extract unique agents for the picker
      const allAgents = newQuestions
        .map((q) => ({ id: q.agentId, name: q.agentName }))
        .filter(Boolean);
      setAgents((prev) => {
        const map = new Map(prev.map((a) => [a.id, a]));
        for (const a of allAgents) map.set(a.id, a);
        return Array.from(map.values());
      });
      setLoadMore(false);
    } catch (err) {
      // Don't overwrite existing questions on error — keep them visible.
    }
  }, [view, agentFilter, loadMore]);

  // Initial load
  useEffect(() => {
    fetchQuestions();
  }, [fetchQuestions]);

  // Poll every 5 seconds (preserves focus and scroll)
  useEffect(() => {
    let cancelled = false;
    let timer = setInterval(() => {
      if (document.visibilityState === "visible" && !cancelled) {
        fetchQuestions();
      }
    }, 5000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [fetchQuestions]);

  // Refresh sidebar count after answering
  const refreshChatCount = useCallback(() => {
    api.getChatStatus().then((data) => {
      if (data) {
        window.dispatchEvent(new CustomEvent("chat-count-update", { detail: data.openQuestions || 0 }));
      }
    }).catch(() => {});
  }, []);

  // Handle answer submission
  const handleAnswer = async (questionId) => {
    const text = answers[questionId] || "";
    if (!text.trim()) return;
    setSending((prev) => ({ ...prev, [questionId]: true }));
    try {
      await api.answerChatQuestion(questionId, text.trim());
      setAnswers((prev) => { const next = { ...prev }; delete next[questionId]; return next; });
      refreshChatCount();
      // Refresh to show updated status
      setTimeout(fetchQuestions, 500);
    } catch (err) {
      if (err.status === 409) {
        setAlreadyAnswered({
          questionId,
          winningAnswer: err.question?.answer?.text || "Another answer was submitted first.",
        });
      }
    } finally {
      setSending((prev) => { const next = { ...prev }; delete next[questionId]; return next; });
    }
  };

  // Handle dismiss
  const handleDismiss = async () => {
    if (!dismissId) return;
    try {
      await api.dismissChatQuestion(dismissId);
      setDismissId(null);
      refreshChatCount();
      setTimeout(fetchQuestions, 500);
    } catch (err) {
      setDismissError(err.message);
    }
  };

  // Handle redeliver
  const handleRedeliver = async (questionId) => {
    try {
      await api.redeliverChatQuestion(questionId);
      setTimeout(fetchQuestions, 500);
    } catch {
      // Silently fail — next poll will show current state.
    }
  };

  // Handle key press in textarea
  const handleKeyDown = (e, questionId) => {
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
      e.preventDefault();
      handleAnswer(questionId);
    }
  };

  // Handle view change
  const handleViewChange = (newView) => {
    setView(newView);
    setQuestions([]);
    setLoadMore(false);
  };

  // Handle agent filter change
  const handleAgentChange = (newAgent) => {
    setAgentFilter(newAgent);
    setQuestions([]);
    setLoadMore(false);
  };

  // Unavailable state
  if (chatStatus !== null && !chatStatus.enabled) {
    return (
      <div className="max-w-3xl mx-auto">
        <PageHeader title="Chat" />
        <div className="flex flex-col items-center justify-center py-20 text-center">
          <MessageSquare className="h-12 w-12 text-muted-foreground mb-4" />
          <h3 className="text-lg font-medium mb-2">Chat is not available</h3>
          {chatStatus.reason && <p className="text-sm text-muted-foreground">{chatStatus.reason}</p>}
          <p className="text-sm text-muted-foreground mt-2">
            Chat is turned on with <code className="text-xs bg-muted px-1 py-0.5 rounded">chat.enabled</code> in the Helm chart.
          </p>
        </div>
      </div>
    );
  }

  if (chatStatus === null && loading) {
    return (
      <div className="max-w-3xl mx-auto">
        <PageHeader title="Chat" />
        <div className="flex items-center justify-center py-20">
          <p className="text-sm text-muted-foreground">Loading chat…</p>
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
            {/* View toggle */}
            <div className="flex rounded-md border border-border overflow-hidden">
              {VIEWS.map((v) => (
                <button
                  key={v.id}
                  type="button"
                  onClick={() => handleViewChange(v.id)}
                  className={cn(
                    "px-3 py-1.5 text-sm transition-colors",
                    view === v.id
                      ? "bg-accent/10 text-accent font-medium"
                      : "text-muted-foreground hover:bg-muted hover:text-foreground"
                  )}
                >
                  {v.label}
                </button>
              ))}
            </div>
            {/* Agent filter */}
            <div className="w-48">
              <Select value={agentFilter} onValueChange={handleAgentChange}>
                <SelectTrigger>
                  <SelectValue placeholder="All agents" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="">All agents</SelectItem>
                  {agents.map((a) => (
                    <SelectItem key={a.id} value={a.id}>{a.name}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </>
        }
      />

      {/* Already answered conflict dialog */}
      {alreadyAnswered && (
        <div className="mb-4 rounded-md border border-amber-500/30 bg-amber-950/30 p-4">
          <p className="text-sm font-medium text-amber-300 mb-1">This question was already answered.</p>
          <p className="text-sm text-muted-foreground mb-2">The answer that counted:</p>
          <pre className="text-sm bg-muted p-3 rounded-md whitespace-pre-wrap font-mono max-h-40 overflow-y-auto">
            {alreadyAnswered.winningAnswer}
          </pre>
          <button
            type="button"
            onClick={() => setAlreadyAnswered(null)}
            className="mt-2 text-sm text-muted-foreground hover:text-foreground"
          >
            Dismiss
          </button>
        </div>
      )}

      {/* Questions list */}
      {questions.length === 0 && !loading ? (
        <div className="flex flex-col items-center justify-center py-20 text-center" aria-live="polite">
          <MessageSquare className="h-12 w-12 text-muted-foreground mb-4" />
          <h3 className="text-lg font-medium mb-2">
            {view === "open" ? "No questions are waiting for you." : "No questions yet."}
          </h3>
          {view === "all" && <p className="text-sm text-muted-foreground">Questions from your agents will appear here.</p>}
        </div>
      ) : (
        <div className="space-y-4" aria-live="polite">
          {questions.map((q) => (
            <QuestionCard
              key={q.id}
              question={q}
              answerDraft={answers[q.id] || ""}
              onAnswerDraftChange={(text) => setAnswers((prev) => ({ ...prev, [q.id]: text }))}
              onSendAnswer={() => handleAnswer(q.id)}
              sending={sending[q.id]}
              onDismiss={() => { setDismissId(q.id); setDismissError(""); }}
              onRedeliver={() => handleRedeliver(q.id)}
              onNavigate={onNavigate}
              onKeyDown={handleKeyDown}
              textareaRef={(el) => { textareaRefs.current[q.id] = el; }}
            />
          ))}
          {questions.length > 0 && (
            <div className="flex justify-center">
              <Button
                variant="secondary"
                onClick={() => setLoadMore(true)}
                className="text-sm"
              >
                Load more
              </Button>
            </div>
          )}
        </div>
      )}

      {/* Dismiss confirmation dialog */}
      <ConfirmDialog
        open={dismissId !== null}
        onOpenChange={(open) => { if (!open) { setDismissId(null); setDismissError(""); } }}
        title="Dismiss question"
        description="The agent won't receive an answer. Are you sure?"
        confirmLabel="Dismiss"
        destructive
        onConfirm={handleDismiss}
      />
      {dismissError && (
        <div className="mt-2 text-sm text-destructive">{dismissError}</div>
      )}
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
  onDismiss,
  onRedeliver,
  onNavigate,
  onKeyDown,
  textareaRef,
}) {
  const { id, kind, agentName, agentId, text, status, answer, delivery, detail, createdAt, waiting, parked } = question;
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
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              onClick={onSendAnswer}
              disabled={sending || !answerDraft.trim()}
              className="gap-1.5"
            >
              <Send className="h-3.5 w-3.5" />
              {sending ? "Sending…" : "Send answer"}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              onClick={onDismiss}
              className="gap-1.5 text-muted-foreground"
            >
              <XCircle className="h-3.5 w-3.5" />
              Dismiss
            </Button>
          </div>
        </div>
      )}

      {isAnswered && answer && (
        <div className="space-y-2">
          <div className="text-xs text-muted-foreground space-x-2">
            <span>Answered by <strong className="text-foreground">{answer.by}</strong></span>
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
                  <Button size="sm" variant="ghost" onClick={onRedeliver} className="gap-1 h-6 px-2 text-xs">
                    <RefreshCw className="h-3 w-3" />
                    Try again
                  </Button>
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
