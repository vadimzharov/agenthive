const RETRY_DELAY_MS = 2500;

function wait(ms, signal) {
  return new Promise((resolve) => {
    if (signal.aborted) return resolve();
    const timer = setTimeout(resolve, ms);
    signal.addEventListener("abort", () => {
      clearTimeout(timer);
      resolve();
    }, { once: true });
  });
}

export async function followBuildLogs({ id, fetchImpl = fetch, isActive, onLogs, onMessage, signal, retryDelayMs = RETRY_DELAY_MS }) {
  while (!signal.aborted) {
    let snapshot = "";
    let retry = false;
    try {
      const response = await fetchImpl(`/api/images/builds/${encodeURIComponent(id)}/logs?follow=true`, {
        signal,
        cache: "no-store",
      });
      if (!response.ok) {
        const body = await response.json().catch(() => ({}));
        if (!signal.aborted) onMessage(body.error || "Build logs are unavailable.");
        retry = isActive();
      } else {
        onMessage("");
        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        while (!signal.aborted) {
          const { value, done } = await reader.read();
          if (done) break;
          snapshot += decoder.decode(value, { stream: true });
          onLogs(snapshot);
        }
        snapshot += decoder.decode();
        if (!signal.aborted) onLogs(snapshot);
        retry = isActive();
      }
    } catch (err) {
      if (signal.aborted || err.name === "AbortError") return;
      if (!signal.aborted) onMessage(err.message || "Build log stream disconnected.");
      retry = isActive();
    }
    if (!retry || signal.aborted) return;
    await wait(retryDelayMs, signal);
  }
}
