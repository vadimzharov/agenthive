export const initialHelperState = () => ({
  status: "nothingAsked", questionID: "", draft: "", answer: "", queuedAhead: 0,
  startedAt: 0, elapsedSeconds: 0, error: "", sent: false, turns: [], pendingQuestion: "",
});

export function canStartNewHelperQuestion(state) {
  if (["sending", "queued", "working", "cancelling"].includes(state.status)) return false;
  return Boolean(state.turns?.length || ["answered", "tooSlow", "failed", "cancelled"].includes(state.status));
}

export function helperStateFromQuestion(question, previous = initialHelperState(), now = Date.now()) {
  const turns = [...(previous.turns || [])];
  if (turns.length && (!question.id || turns.at(-1)?.id === question.id || previous.pendingQuestion)) {
    const last = turns.at(-1);
    turns[turns.length - 1] = { ...last, id: question.id || last.id, answer: question.answer || last.answer || "" };
  }
  const next = { ...previous, questionID: question.id || previous.questionID, answer: question.answer || "", queuedAhead: question.queuedAhead || 0,
    turns,
    elapsedSeconds: previous.startedAt ? Math.max(0, Math.floor((now - previous.startedAt) / 1000)) : previous.elapsedSeconds };
  if (question.status === "Queued") return { ...next, status: "queued", startedAt: 0, elapsedSeconds: 0, sent: true };
  if (question.status === "Running") {
    const startedAt = previous.startedAt || now;
    return { ...next, status: "working", startedAt, elapsedSeconds: Math.max(0, Math.floor((now - startedAt) / 1000)), sent: true };
  }
  if (previous.startedAt && turns.length) turns[turns.length - 1] = { ...turns.at(-1), elapsedSeconds: Math.max(0, Math.floor((now - previous.startedAt) / 1000)) };
  if (question.errorCode === "time_limit") return { ...next, status: "tooSlow", sent: true };
  if (question.status === "Succeeded") return { ...next, status: "answered", sent: true };
  if (question.status === "Cancelled") return { ...next, status: "cancelled", sent: true };
  if (question.status === "Cancelling") return { ...next, status: "cancelling", sent: true };
  if (question.status === "Failed") return { ...next, status: "failed", error: question.errorCode || "task_failed", sent: true };
  return { ...next, status: "failed", error: "task_failed", sent: true };
}

export function helperStateFromError(error, previous = initialHelperState()) {
  const knownCode = error?.body?.code;
  if (knownCode === "question_closed") return previous;
  if (previous.questionID && previous.sent && (error instanceof TypeError || (error?.status >= 500 && !knownCode))) return previous;
  const code = error?.body?.code || "helper_unavailable";
  const status = {
    queue_full: "queueFull", user_busy: "busy", helper_busy: "busy",
    helper_stopped: "helperStopped", helper_unavailable: "helperUnavailable",
    conversation_too_old: "conversationTooOld", question_not_found: "conversationTooOld",
  }[code] || "failed";
  if (status === "helperStopped" || status === "helperUnavailable") {
    const resumeStatus = previous.status === "sending" ? "nothingAsked" : previous.status;
    return { ...previous, status, resumeStatus, error: code, sent: false };
  }
  return { ...previous, status, error: code, sent: false };
}

export function helperReducer(state, event) {
  switch (event.type) {
  case "draft": return { ...state, draft: event.value };
  case "asking": return { ...state, status: "sending", answer: "", startedAt: 0, elapsedSeconds: 0, error: "", sent: false, pendingQuestion: event.question || state.draft };
  case "accepted": {
    const turn = { id: event.question.id, question: state.pendingQuestion || state.draft, answer: "", elapsedSeconds: 0 };
    return helperStateFromQuestion(event.question, { ...state, turns: [...(state.turns || []), turn], pendingQuestion: "", questionID: event.question.id, startedAt: 0, answer: "", sent: true }, event.now || Date.now());
  }
  case "question": return helperStateFromQuestion(event.question, state, event.now || Date.now());
  case "error": return helperStateFromError(event.error, state);
  case "elapsed": {
    if (state.status !== "working" || !state.startedAt) return state;
    const turns = [...(state.turns || [])];
    if (turns.length) turns[turns.length - 1] = { ...turns.at(-1), elapsedSeconds: event.seconds };
    return { ...state, elapsedSeconds: event.seconds, turns };
  }
  case "cancelled": return { ...state, status: "cancelled" };
  case "cancelling": return { ...state, status: "cancelling" };
  case "available": {
    if (!["helperStopped", "helperUnavailable"].includes(state.status)) return state;
    const status = state.resumeStatus || (state.turns?.length ? (state.turns.at(-1)?.answer ? "answered" : "nothingAsked") : "nothingAsked");
    const { resumeStatus, ...rest } = state;
    return { ...rest, status, error: "" };
  }
  case "new": return { ...initialHelperState(), draft: state.draft };
  case "close": return state;
  default: return state;
  }
}

export function helperQuestionPayload(placeID, place, question, fields, continueID = "", capabilityDocs = "") {
  return {
    place: placeID,
    docsPage: place.docsPage,
    fields: fields.filter(({ value }) => value).map(({ label, value }) => ({ label, value })),
    question,
    ...(capabilityDocs ? { capabilityDocs } : {}),
    ...(continueID ? { continue: continueID } : {}),
  };
}
