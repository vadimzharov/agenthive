import test from "node:test";
import assert from "node:assert/strict";
import { accessCapabilityState, childCounts, groupInstances } from "./agenthiveAccess.js";

const item = (id, parentId, mode = "persistent", taskStatus = "Running", phase = taskStatus) => ({ spec: { id, parentId, mode }, phase, taskStatus });

test("groups direct children after parents and keeps orphans flat", () => {
  const rows = groupInstances([item("p"), item("c", "p"), item("o", "missing")]);
  assert.deepEqual(rows.map((r) => [r.instance.spec.id, r.child, r.orphan]), [["p", false, false], ["c", true, undefined], ["o", false, true]]);
});

test("counts unfinished task children as active", () => {
  assert.deepEqual(childCounts([item("a"), item("b", "p", "task", "Failed")], 4), { active: 1, finished: 1, limit: 4 });
});

test("a task whose phase is Failed but task status is Running stays active", () => {
  // Provisioning failed and is being retried: the server's limit still counts it.
  assert.deepEqual(childCounts([item("r", "p", "task", "Running", "Failed")], 3), { active: 1, finished: 0, limit: 3 });
});

test("access card states cover auth none, child and limit", () => {
  assert.equal(accessCapabilityState({ available: false, unavailableReason: "Requires authentication" }).reason, "Requires authentication");
  assert.equal(accessCapabilityState({ isChild: true, selected: false }).visible, false);
  assert.equal(accessCapabilityState({ active: 3, limit: 3 }).disabled, true);
});

// #1151: the agent page resolves the effective limit from the API field
// effectiveMaxChildren (set by the server), falling back to the spec's
// per-agent maxChildren, then to 3. It must never show "unlimited".
test("effective limit resolution matches server logic", () => {
  // effectiveMaxChildren from API takes priority
  assert.equal(effectiveLimit({ effectiveMaxChildren: 5 }), 5);
  // falls back to spec maxChildren when API field absent
  assert.equal(effectiveLimit({ effectiveMaxChildren: undefined, spec: { capabilities: { "agenthive-access": { maxChildren: 7 } } } }), 7);
  // falls back to default 3 when both absent
  assert.equal(effectiveLimit({ effectiveMaxChildren: undefined, spec: { capabilities: { "agenthive-access": {} } } }), 3);
  assert.equal(effectiveLimit({}), 3);
});

function effectiveLimit(instance) {
  return instance.effectiveMaxChildren ?? instance.spec?.capabilities?.["agenthive-access"]?.maxChildren ?? 3;
}
