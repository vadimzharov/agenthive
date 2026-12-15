import { test } from "node:test";
import assert from "node:assert/strict";
import { deletionProtectionChanged, onlyDeletionProtectionChanged } from "./deletionProtection.js";
import { buildEditDiffRows } from "./editDiff.js";

test("deletionProtectionChanged: turning protection on or off is a change", () => {
  assert.equal(deletionProtectionChanged({ deletionProtection: true }, {}), true);
  assert.equal(deletionProtectionChanged({ deletionProtection: true }, { deletionProtection: false }), true);
  assert.equal(deletionProtectionChanged({ deletionProtection: false }, { deletionProtection: true }), true);
});

test("deletionProtectionChanged: same value is no change, an omitted field means off", () => {
  assert.equal(deletionProtectionChanged({ deletionProtection: true }, { deletionProtection: true }), false);
  assert.equal(deletionProtectionChanged({ deletionProtection: false }, {}), false);
  assert.equal(deletionProtectionChanged({}, { deletionProtection: false }), false);
});

test("onlyDeletionProtectionChanged: only the checkbox → the protection endpoint", () => {
  const initial = { tags: ["a"], deletionProtection: true, imageTag: "" };
  const form = { ...initial, deletionProtection: false };
  assert.equal(onlyDeletionProtectionChanged(form, initial, { deletionProtection: true }), true);
});

test("onlyDeletionProtectionChanged: checkbox plus another field → full update", () => {
  const initial = { tags: ["a"], deletionProtection: false, imageTag: "" };
  const form = { ...initial, deletionProtection: true, imageTag: "1.2" };
  assert.equal(onlyDeletionProtectionChanged(form, initial, {}), false);
});

test("onlyDeletionProtectionChanged: no protection change → false", () => {
  const initial = { tags: [], deletionProtection: false };
  assert.equal(onlyDeletionProtectionChanged({ ...initial }, initial, {}), false);
});

test("review step lists a deletion protection change", () => {
  const rows = buildEditDiffRows({
    baseline: { agent: { deletionProtection: true } },
    current: { agent: { deletionProtection: false } },
    labels: { agent: { deletionProtection: "Deletion protection" } },
  });
  assert.deepStrictEqual(rows.map(({ label, before, after }) => ({ label, before, after })), [
    { label: "Deletion protection", before: "On", after: "Off" },
  ]);
});
