import test from "node:test";
import assert from "node:assert/strict";
import { createDirtyRegistry, sameSettingValue } from "./dirtyRegistry.js";

test("dirty registry tracks cards per group", () => {
  const r = createDirtyRegistry();
  assert.equal(r.isDirty(), false);
  r.set("domain", "routing", true);
  r.set("routes", "routing", true);
  r.set("images", "defaults", true);
  assert.equal(r.isDirty(), true);
  assert.equal(r.isDirty("routing"), true);
  assert.equal(r.isDirty("storage"), false);
  assert.deepEqual([...r.dirtyGroups()].sort(), ["defaults", "routing"]);
  r.set("domain", "routing", false);
  assert.equal(r.isDirty("routing"), true, "another routing card is still dirty");
  r.set("routes", "routing", false);
  assert.equal(r.isDirty("routing"), false);
  assert.deepEqual([...r.dirtyGroups()], ["defaults"]);
});

test("dirty registry notifies only on changes", () => {
  const r = createDirtyRegistry();
  let calls = 0;
  const off = r.subscribe(() => calls++);
  r.set("a", "g", false);
  assert.equal(calls, 0, "clean to clean is not a change");
  r.set("a", "g", true);
  r.set("a", "g", true);
  assert.equal(calls, 1, "dirty to dirty is not a change");
  r.set("a", "g", false);
  assert.equal(calls, 2);
  off();
  r.set("a", "g", true);
  assert.equal(calls, 2, "unsubscribed");
});

test("sameSettingValue compares by content", () => {
  assert.equal(sameSettingValue({ a: 1, b: ["x"] }, { a: 1, b: ["x"] }), true);
  assert.equal(sameSettingValue({ a: "1" }, { a: 1 }), false);
  assert.equal(sameSettingValue([], []), true);
  assert.equal(sameSettingValue(null, ""), false);
});
