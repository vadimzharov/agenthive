import test from "node:test";
import assert from "node:assert/strict";
import { handoffStateText, isSafeArtifactURL } from "./handoffHelpers.js";

test("handoff states have clear descriptions", () => {
  assert.equal(handoffStateText({ state: "pending" }), "Handoff pending while the task is queued or running.");
  assert.equal(handoffStateText({ state: "submitted" }), "Handoff submitted.");
  assert.equal(handoffStateText({ state: "missing" }), "No handoff: the agent finished without writing one");
  assert.equal(handoffStateText({ state: "invalid" }), "Handoff is invalid.");
  assert.equal(handoffStateText({ state: "disabled" }), "Handoff disabled for this task.");
});

test("invalid handoffs include the server's reason", () => {
  assert.equal(handoffStateText({ state: "invalid", reason: "File exceeds 8192 bytes" }), "Handoff is invalid. File exceeds 8192 bytes");
});

test("only HTTP and HTTPS artifact URLs can become links", () => {
  assert.equal(isSafeArtifactURL("https://example.com/artifact"), true);
  assert.equal(isSafeArtifactURL("http://example.com/artifact"), true);
  assert.equal(isSafeArtifactURL("javascript:alert(1)"), false);
  assert.equal(isSafeArtifactURL("data:text/html,unsafe"), false);
  assert.equal(isSafeArtifactURL("not a URL"), false);
});
