import { test } from "node:test";
import strict from "node:assert/strict";
import { currentTaskHandoff } from "./currentTaskHandoff.js";

test("currentTaskHandoff: null for non-task instance", () => {
  strict.equal(
    currentTaskHandoff({ spec: { mode: "persistent", taskRun: 1 }, taskHandoff: { run: 1, state: "submitted" } }),
    null,
  );
});

test("currentTaskHandoff: null when taskHandoff is absent", () => {
  strict.equal(
    currentTaskHandoff({ spec: { mode: "task" } }),
    null,
  );
});

test("currentTaskHandoff: returns handoff when run matches (default taskRun=1)", () => {
  const inst = { spec: { mode: "task" }, taskHandoff: { run: 1, state: "submitted", outcome: "completed" } };
  const result = currentTaskHandoff(inst);
  strict.equal(result.state, "submitted");
  strict.equal(result.outcome, "completed");
});

test("currentTaskHandoff: returns handoff when run matches (explicit taskRun)", () => {
  const inst = { spec: { mode: "task", taskRun: 3 }, taskHandoff: { run: 3, state: "missing" } };
  const result = currentTaskHandoff(inst);
  strict.equal(result.state, "missing");
});

test("currentTaskHandoff: null when run does not match", () => {
  const inst = { spec: { mode: "task", taskRun: 2 }, taskHandoff: { run: 1, state: "submitted" } };
  strict.equal(currentTaskHandoff(inst), null);
});

test("currentTaskHandoff: null for disabled handoff", () => {
  const inst = { spec: { mode: "task" }, taskHandoff: { run: 1, state: "disabled" } };
  const result = currentTaskHandoff(inst);
  strict.equal(result.state, "disabled");
});

test("currentTaskHandoff: null for null/undefined instance", () => {
  strict.equal(currentTaskHandoff(null), null);
  strict.equal(currentTaskHandoff(undefined), null);
});
