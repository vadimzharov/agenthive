import { test } from "node:test";
import assert from "node:assert/strict";
import { computeBlockingState } from "./blockingState.js";

const steps = [
  { label: "Agent" },
  { label: "Repositories" },
  { label: "Capabilities" },
  { label: "Skills" },
];

function blockingState(stepStatuses = [], nameErrors = [], editing = false) {
  return computeBlockingState(steps, stepStatuses, nameErrors, editing);
}

test("no errors does not block", () => {
  assert.deepStrictEqual(blockingState(["", "", "", ""]), {
    blocked: false,
    firstStep: null,
    message: "",
  });
});

test("warnings do not block", () => {
  assert.deepStrictEqual(blockingState(["warning", "", "", ""]), {
    blocked: false,
    firstStep: null,
    message: "",
  });
});

test("the lower-index step is the first blocking step", () => {
  assert.deepStrictEqual(blockingState(["", "error", "error", ""]), {
    blocked: true,
    firstStep: 1,
    message: "Fix Repositories to create.",
  });
});

test("missing name alone does not block (no step errors)", () => {
  assert.deepStrictEqual(blockingState(["", "", "", ""], ["Name is required"]), {
    blocked: false,
    firstStep: null,
    message: "",
  });
});

test("invalid name blocks and directs the user to the name field", () => {
  assert.deepStrictEqual(blockingState(["error", "", "", ""], ["Name: lowercase letters, digits and '-'"]), {
    blocked: true,
    firstStep: 0,
    message: "Fix the name (top) to create.",
  });
});

test("edit errors direct the user to save", () => {
  assert.deepStrictEqual(blockingState(["", "", "error", ""], [], true), {
    blocked: true,
    firstStep: 2,
    message: "Fix Capabilities to save.",
  });
});
