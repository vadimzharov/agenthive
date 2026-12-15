import test from "node:test";
import assert from "node:assert/strict";
import { followBuildLogs } from "./buildLogs.js";

test("retries unavailable logs and replaces the full snapshot after reconnect", async () => {
  let calls = 0;
  let active = true;
  const snapshots = [];
  const messages = [];
  const fetchImpl = async () => {
    calls++;
    if (calls === 1) return { ok: false, status: 404, json: async () => ({ error: "logs unavailable" }) };
    if (calls === 2) return { ok: false, status: 409, json: async () => ({ error: "not started" }) };
    active = false;
    return new Response(new ReadableStream({
      start(controller) {
        controller.enqueue(new TextEncoder().encode("line one\n"));
        controller.close();
      },
    }));
  };
  const controller = new AbortController();
  await followBuildLogs({
    id: "build-1",
    fetchImpl,
    isActive: () => active,
    onLogs: (value) => snapshots.push(value),
    onMessage: (value) => messages.push(value),
    signal: controller.signal,
    retryDelayMs: 0,
  });
  assert.equal(calls, 3);
  assert.equal(snapshots.at(-1), "line one\n");
  assert.deepEqual(messages, ["logs unavailable", "not started", ""]);
});

test("reconnected log snapshots replace content instead of duplicating lines", async () => {
  let calls = 0;
  let active = true;
  const snapshots = [];
  const fetchImpl = async () => {
    calls++;
    if (calls === 2) active = false;
    return new Response(new ReadableStream({
      start(controller) {
        controller.enqueue(new TextEncoder().encode("line one\n"));
        controller.close();
      },
    }));
  };
  await followBuildLogs({
    id: "build-1",
    fetchImpl,
    isActive: () => active,
    onLogs: (value) => snapshots.push(value),
    onMessage: () => {},
    signal: new AbortController().signal,
    retryDelayMs: 0,
  });
  assert.equal(calls, 2);
  assert.equal(snapshots.at(-1), "line one\n");
});
