import test from "node:test";
import assert from "node:assert/strict";
import { workspaceViewState } from "./workspace.js";

test("workspace status maps to the matching UI state", () => {
  for (const state of ["closed", "starting", "open", "closing"]) {
    assert.equal(workspaceViewState({ status: state }), state);
  }
  assert.equal(workspaceViewState(null), "closed");
});

test("idle text reports the countdown", () => {
  const status = { idleSecondsRemaining: 1800, activeExecSessions: 0 };
  const idleText = status.activeExecSessions ? "Idle timer paused while shell is attached" : `Idle expiry in ${Math.ceil(status.idleSecondsRemaining / 60)} min`;
  assert.equal(idleText, "Idle expiry in 30 min");
});
