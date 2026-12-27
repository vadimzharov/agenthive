import React, { Component, useEffect, useRef, useState } from "react";
import { api } from "../../lib/api";
import { HELPER_PLACES, helperPlaceContext } from "../../lib/docsLinks";
import { canStartNewHelperQuestion, helperQuestionPayload, helperReducer, initialHelperState } from "../../lib/helper/state";
import { HelperAnswerMarkdown } from "../../lib/helper/answerMarkdown.jsx";
import { Button } from "../ui/button";

const PRIVACY_NOTE = "Questions aren’t private: the helper’s owner and admins can read them. Don’t paste secrets.";
const SPEED_NOTE = "How fast this is depends on the helper’s model and how busy it is.";

function savedPanel(storageKey) {
  try {
    const raw = sessionStorage.getItem(`agenthive.askHelper.${storageKey}`);
    if (!raw) return initialHelperState();
    const saved = JSON.parse(raw);
    if (!saved || typeof saved !== "object" || typeof saved.status !== "string") return initialHelperState();
    return { ...initialHelperState(), ...saved };
  } catch { return initialHelperState(); }
}

export class HelperPanelBoundary extends Component {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  render() {
    if (this.state.failed) return <div className="rounded-lg border border-destructive p-4 text-sm" role="alert"><p>The helper panel hit an error. Close and reopen it to try again.</p><button type="button" className="mt-2 rounded border border-border px-3 py-1" onClick={this.props.onClose}>Close Ask helper</button></div>;
    return this.props.children;
  }
}

function alertFor(state) {
  switch (state.status) {
  case "queueFull": return "Too many questions are waiting. Your question wasn’t sent. Try again in a minute.";
  case "busy": return "You already have an open question. Wait for it to finish or cancel it.";
  case "helperStopped": return "The helper isn’t running, so it can’t answer now. Ask an administrator to start it.";
  case "helperUnavailable": return "The helper is unavailable right now. Try again later.";
  case "conversationTooOld": return "This conversation is too old to continue. Start a new question.";
  case "failed": return "The helper couldn’t answer this question. Try again.";
  default: return "";
  }
}

export function AskHelperPanel({ placeID, values, onClose, returnFocusRef, availability, conversationKey = "default", className, insideDialog = false, onCreateHelper, onOptionalToggle }) {
  const place = HELPER_PLACES[placeID];
  const storageKey = conversationKey;
  const [state, dispatch] = React.useReducer(helperReducer, storageKey, savedPanel);
  const [excludedOptional, setExcludedOptional] = useState(() => Object.fromEntries(place.fields.filter((field) => field.canSwitchOff).map((field) => [field.key, !field.defaultOn])));
  const [optionalErrors, setOptionalErrors] = useState({});
  const [showContext, setShowContext] = useState(false);
  const [lastQuestion, setLastQuestion] = useState(() => savedPanel(storageKey).lastQuestion || "");
  const inputRef = useRef(null);
  const panelRef = useRef(null);
  const conversationRef = useRef(null);
  const context = helperPlaceContext(placeID, values, excludedOptional);

  async function toggleOptional(field, enabled) {
    setExcludedOptional((current) => ({ ...current, [field.key]: !enabled }));
    setOptionalErrors((current) => ({ ...current, [field.key]: "" }));
    try { await onOptionalToggle?.(field.key, enabled); }
    catch (error) { setOptionalErrors((current) => ({ ...current, [field.key]: error.userMessage || "Log lines couldn't be loaded." })); }
  }

  useEffect(() => {
    inputRef.current?.focus({ preventScroll: true });
    if (window.matchMedia("(max-width: 1023px)").matches) panelRef.current?.scrollIntoView({ block: "start", behavior: "smooth" });
  }, []);
  useEffect(() => {
    if (availability?.reason === "helper_stopped") dispatch({ type: "error", error: { body: { code: "helper_stopped" } } });
    else if (availability?.available) dispatch({ type: "available" });
    else if (availability && availability.reason !== "not_configured") dispatch({ type: "error", error: { body: { code: "helper_unavailable" } } });
  }, [availability?.available, availability?.reason]);
  useEffect(() => {
    try { sessionStorage.setItem(`agenthive.askHelper.${storageKey}`, JSON.stringify({ ...state, lastQuestion })); } catch { /* Storage can be disabled by the browser. */ }
  }, [storageKey, state, lastQuestion]);
  useEffect(() => {
    function onKeyDown(event) {
      if (event.key === "Escape" && panelRef.current?.contains(event.target)) { event.stopPropagation(); onClose(); returnFocusRef?.current?.focus(); }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onClose, returnFocusRef]);

  useEffect(() => {
    if (!state.questionID || !["queued", "working", "cancelling"].includes(state.status)) return undefined;
    let active = true;
    let timer;
    let controller;
    const poll = async () => {
      if (!active || document.hidden) return;
      controller = new AbortController();
      try {
        const question = await api.readHelperQuestion(state.questionID, 3, controller.signal);
        if (active) dispatch({ type: "question", question });
      } catch (error) {
        if (active && error.name !== "AbortError") {
          dispatch({ type: "error", error });
          if (error.status === 404) return;
          timer = setTimeout(poll, error instanceof TypeError || (error.status >= 500 && !error.body?.code) ? 5000 : 500);
          return;
        }
      }
      if (active && !document.hidden) timer = setTimeout(poll, 500);
    };
    timer = setTimeout(poll, 500);
    const visibilityChanged = () => {
      if (document.hidden) { clearTimeout(timer); controller?.abort(); }
      else { clearTimeout(timer); void poll(); }
    };
    document.addEventListener("visibilitychange", visibilityChanged);
    return () => { active = false; clearTimeout(timer); controller?.abort(); document.removeEventListener("visibilitychange", visibilityChanged); };
  }, [state.questionID, state.status]);

  useEffect(() => {
    if (state.status !== "working" || !state.startedAt) return undefined;
    const timer = setInterval(() => dispatch({ type: "elapsed", seconds: Math.max(0, Math.floor((Date.now() - state.startedAt) / 1000)) }), 1000);
    return () => clearInterval(timer);
  }, [state.startedAt, state.status]);

  // Scroll only the conversation: scrollIntoView would move the page too.
  useEffect(() => {
    const box = conversationRef.current;
    if (box && state.turns?.length) box.scrollTop = box.scrollHeight;
  }, [state.turns?.length, state.turns?.at(-1)?.answer]);

  async function ask(text = state.draft, continuation = false) {
    if (!text.trim()) return;
    continuation ||= Boolean(state.turns?.length && state.questionID);
    setLastQuestion(text);
    dispatch({ type: "asking", question: text });
    try {
      const payload = helperQuestionPayload(placeID, place, text, context, continuation ? state.questionID : "");
      const question = await api.askHelper(payload);
      dispatch({ type: "accepted", question });
      dispatch({ type: "draft", value: "" });
    } catch (error) { dispatch({ type: "error", error }); }
  }

  async function cancel() {
    try {
      await api.cancelHelperQuestion(state.questionID);
      dispatch({ type: "cancelling" });
    } catch (error) { dispatch({ type: "error", error }); }
  }

  const waiting = ["queued", "working", "cancelling"].includes(state.status);
  const alert = alertFor(state);
  const announcement = ({ queued: state.queuedAhead === 0 ? "Waiting to start." : `${state.queuedAhead} questions ahead of yours.`, working: "The helper is working.", answered: "The helper answered.", tooSlow: "The helper did not answer within 60 seconds.", cancelling: "Cancelling the question.", cancelled: "The question was cancelled.", helperStopped: "The helper is stopped.", helperUnavailable: "The helper is unavailable.", queueFull: "The helper queue is full.", busy: "You already have an open question.", failed: "The helper could not answer the question.", conversationTooOld: "This conversation is too old to continue." })[state.status] || "";
  return <aside ref={panelRef} aria-label="Ask helper" className={className || "flex h-[calc(100dvh-2.75rem)] min-h-0 w-full scroll-mt-11 flex-col border-l border-border bg-background lg:sticky lg:top-8 lg:h-[calc(100dvh-4rem)] lg:w-[25rem] lg:shrink-0"}>
    <header className="flex items-center justify-between border-b border-border px-4 py-3">
      {insideDialog && <Button type="button" size="sm" variant="ghost" aria-label="Close Ask helper" onClick={() => { onClose(); returnFocusRef?.current?.focus(); }}>×</Button>}
      <h2 className={insideDialog ? "ml-2 font-semibold" : "font-semibold"}>Ask helper</h2>
      <div className={`flex gap-2 ${insideDialog ? "ml-auto" : ""}`}>{availability?.available && canStartNewHelperQuestion(state) && <Button type="button" size="sm" variant="secondary" onClick={() => { dispatch({ type: "new" }); setLastQuestion(""); }}>New question</Button>}{!insideDialog && <Button type="button" size="sm" variant="ghost" aria-label="Close Ask helper" onClick={() => { onClose(); returnFocusRef?.current?.focus(); }}>×</Button>}</div>
    </header>
    <p className="sr-only" aria-live="polite">{announcement}</p>
    {availability?.reason === "not_configured" ? <div className="flex-1 space-y-4 overflow-y-auto p-4 text-sm">
      <p><strong>No helper is selected yet.</strong> An administrator can create the built-in AgentHive helper agent and select it in Settings.</p>
      <ol className="list-inside list-decimal space-y-3">
        <li>{insideDialog ? "Create a separate agent from the built-in AgentHive helper template. Your current form stays open." : <><span>Create a helper agent from the built-in template.</span><div className="mt-2"><Button type="button" size="sm" onClick={onCreateHelper}>Create AgentHive helper agent</Button></div></>}</li>
        <li>Choose that agent in <a className="text-accent underline" href="/settings/ask-helper">Settings</a>.</li>
      </ol>
      <a className="text-accent underline" href="/docs/admin/ask-helper/" target="_blank" rel="noopener">Read the setup and privacy notes</a>
    </div> : <>
    <div ref={conversationRef} className="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
      <section className="rounded-md border border-border p-3 text-xs text-muted-foreground">
        <p>Sent with your question: {place.title}</p>
        {place.fields.filter((field) => field.canSwitchOff).map((field) => {
          const shown = helperPlaceContext(placeID, values, {}).find((item) => item.label === field.label);
          return <div key={field.label} className="mt-1"><label className="flex items-center gap-2"><input type="checkbox" checked={!excludedOptional[field.key]} onChange={(event) => toggleOptional(field, event.target.checked)} />{field.label}{shown?.truncated && <span>(shortened to fit)</span>}{field.warning && <span className="text-amber-400">{field.warning}</span>}</label>{optionalErrors[field.key] && <p role="alert" className="mt-1 text-xs text-destructive">{optionalErrors[field.key]}</p>}</div>;
        })}
        <button type="button" className="mt-1 text-accent underline" onClick={() => setShowContext((shown) => !shown)}>{showContext ? "Hide what is sent" : "Show what is sent"}</button>
        {showContext && <div className="mt-3 space-y-2">{context.filter((field) => field.value).map((field) => <div key={field.label}><strong>{field.label}{field.truncated ? " (shortened to fit)" : ""}</strong><pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap rounded bg-muted p-2">{field.value}</pre></div>)}</div>}
      </section>
      {state.status === "nothingAsked" && place.suggestedQuestions.map((question) => <button key={question} type="button" className="block w-full rounded-md border border-border p-3 text-left text-sm hover:bg-muted" onClick={() => dispatch({ type: "draft", value: question })}>{question}</button>)}
      {state.turns?.map((turn, index) => <React.Fragment key={`${turn.id || index}-${index}`}><p className="ml-auto w-fit max-w-[90%] rounded-lg border border-accent/40 bg-accent/10 px-3 py-2 text-sm">{turn.question}</p>{turn.answer && <HelperAnswerMarkdown>{turn.answer}</HelperAnswerMarkdown>}</React.Fragment>)}
      {lastQuestion && state.sent && !(state.turns || []).length && <p className="ml-auto w-fit max-w-[90%] rounded-lg border border-accent/40 bg-accent/10 px-3 py-2 text-sm">{lastQuestion}</p>}
      {state.status === "queued" && <p className="text-sm"><span aria-hidden="true" className="mr-2 inline-block h-2 w-2 rounded-full bg-amber-400" />{state.queuedAhead === 0 ? "Waiting to start…" : `${state.queuedAhead} question${state.queuedAhead === 1 ? "" : "s"} ahead of yours`}</p>}
      {state.status === "sending" && <p className="text-sm">Sending…</p>}
      {state.status === "working" && <><p className="text-sm"><span aria-hidden="true" className="mr-2 inline-block h-2 w-2 rounded-full bg-amber-400" />Working… {state.elapsedSeconds} s</p><p className="text-xs text-muted-foreground">{SPEED_NOTE}</p></>}
      {state.status === "cancelled" && <p className="text-sm text-muted-foreground">Question cancelled.</p>}
      {!state.turns?.length && state.answer && <HelperAnswerMarkdown>{state.answer}</HelperAnswerMarkdown>}
      {state.status === "answered" && <p className="text-xs text-muted-foreground">Answered in {Math.max(1, state.elapsedSeconds)} s by a model. Check it before you use it.</p>}
      {state.status === "tooSlow" && <div className="rounded-md border border-destructive bg-destructive/10 p-3 text-sm">The helper didn’t answer within 60 seconds. Its model may be busy.</div>}
      {alert && <div role="alert" className="rounded-md border border-destructive bg-destructive/10 p-3 text-sm">{alert}</div>}
      {(state.status === "tooSlow" || state.status === "failed") && <Button type="button" variant="secondary" size="sm" onClick={() => void ask(lastQuestion)}>Try again</Button>}
      {state.status === "helperStopped" && <a className="text-sm text-accent underline" href={place.docsPage} target="_blank" rel="noopener">Read the docs for this page</a>}
    </div>
    <form className="space-y-2 border-t border-border p-4" onSubmit={(event) => { event.preventDefault(); void ask(state.draft, Boolean(state.turns?.length)); }}>
      <textarea ref={inputRef} value={state.draft} readOnly={state.status === "sending"} onChange={(event) => dispatch({ type: "draft", value: event.target.value })} placeholder={state.status === "answered" ? "Ask a follow-up…" : "Ask about this page…"} className="min-h-20 w-full resize-y rounded-md border border-border bg-background p-3 text-sm" />
      <p className="text-xs text-muted-foreground">{PRIVACY_NOTE}</p>
      <div className="flex justify-end">{state.status === "sending" ? <Button type="button" disabled>Sending…</Button> : waiting ? <Button type="button" variant="secondary" disabled={state.status === "cancelling"} onClick={() => void cancel()}>{state.status === "cancelling" ? "Cancelling…" : "Cancel"}</Button> : <Button type="submit">Ask</Button>}</div>
    </form>
    </>}
  </aside>;
}
