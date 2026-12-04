import test from "node:test";
import assert from "node:assert/strict";
import { accessCapabilityState, childCounts, groupInstances } from "./agenthiveAccess.js";

const item = (id, parentId, mode = "persistent", phase = "Running") => ({ spec: { id, parentId, mode }, phase });

test("groups direct children after parents and keeps orphans flat", () => {
  const rows = groupInstances([item("p"), item("c", "p"), item("o", "missing")]);
  assert.deepEqual(rows.map((r) => [r.instance.spec.id, r.child, r.orphan]), [["p", false, false], ["c", true, undefined], ["o", false, true]]);
});

test("counts unfinished task children as active", () => {
  assert.deepEqual(childCounts([item("a"), item("b", "p", "task", "Failed")], 4), { active: 1, finished: 1, limit: 4 });
});

test("access card states cover auth none, child and limit", () => {
  assert.equal(accessCapabilityState({ available: false, unavailableReason: "Requires authentication" }).reason, "Requires authentication");
  assert.equal(accessCapabilityState({ isChild: true, selected: false }).visible, false);
  assert.equal(accessCapabilityState({ active: 3, limit: 3 }).disabled, true);
});
