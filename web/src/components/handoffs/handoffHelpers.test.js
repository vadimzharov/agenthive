import test from "node:test";
import assert from "node:assert/strict";
import { handoffBadge, handoffStateText, isSafeArtifactURL } from "./handoffHelpers.js";

test("handoff states have clear descriptions", () => {
  assert.equal(handoffStateText({ state: "pending" }), "Handoff pending while the task is queued or running.");
  assert.equal(handoffStateText({ state: "submitted" }), "");
  assert.equal(handoffStateText({ state: "missing" }), "No handoff: the agent finished without writing one");
  assert.equal(handoffStateText({ state: "invalid" }), "Handoff is invalid.");
  assert.equal(handoffStateText({ state: "disabled" }), "Handoff disabled for this task.");
});

test("invalid handoffs include the server's reason", () => {
  assert.equal(handoffStateText({ state: "invalid", reason: "handoff exceeds the 8192 byte limit" }), "Invalid handoff: Handoff exceeds the 8 KiB limit");
  assert.equal(handoffStateText({ state: "invalid", reason: "wrong format" }), "Invalid handoff: Wrong format");
});

test("handoff badges distinguish every state and color outcomes", () => {
  assert.deepEqual(handoffBadge({ state: "submitted", outcome: "completed" }), { label: "completed", color: "border-emerald-500/40 text-emerald-700 dark:text-emerald-300" });
  assert.deepEqual(handoffBadge({ state: "submitted", outcome: "partial" }), { label: "partial", color: "border-amber-500/40 text-amber-700 dark:text-amber-300" });
  assert.deepEqual(handoffBadge({ state: "submitted", outcome: "blocked" }), { label: "blocked", color: "border-amber-500/40 text-amber-700 dark:text-amber-300" });
  assert.deepEqual(handoffBadge({ state: "submitted", outcome: "failed" }), { label: "failed", color: "border-red-500/40 text-red-700 dark:text-red-300" });
  assert.deepEqual(handoffBadge({ state: "submitted", outcome: "unspecified" }), { label: "submitted", color: "border-border text-muted-foreground" });
  assert.deepEqual(handoffBadge({ state: "missing", outcome: "unspecified" }), { label: "no handoff", color: "border-amber-500/40 text-amber-700 dark:text-amber-300" });
  assert.deepEqual(handoffBadge({ state: "invalid", outcome: "unspecified" }), { label: "invalid", color: "border-red-500/40 text-red-700 dark:text-red-300" });
  assert.deepEqual(handoffBadge({ state: "pending", outcome: "unspecified" }), { label: "pending", color: "border-border text-muted-foreground" });
  assert.deepEqual(handoffBadge({ state: "disabled", outcome: "unspecified" }), { label: "disabled", color: "border-border text-muted-foreground" });
});

test("only HTTP and HTTPS artifact URLs can become links", () => {
  assert.equal(isSafeArtifactURL("https://example.com/artifact"), true);
  assert.equal(isSafeArtifactURL("http://example.com/artifact"), true);
  assert.equal(isSafeArtifactURL("javascript:alert(1)"), false);
  assert.equal(isSafeArtifactURL("data:text/html,unsafe"), false);
  assert.equal(isSafeArtifactURL("not a URL"), false);
});
