import test from "node:test";
import assert from "node:assert/strict";
import { tagsChanged, updateTagsDraft } from "./tags.js";

test("tag draft keeps the user's in-progress spelling while emitting normalized tags", () => {
  let emitted;
  const draft = "Team:Payments, Exper";
  const result = updateTagsDraft(draft, (tags) => { emitted = tags; });
  assert.equal(result.error, "");
  assert.equal(draft, "Team:Payments, Exper");
  assert.deepEqual(emitted, ["exper", "team:payments"]);
});

test("tag-only edits count as dialog changes regardless of ordering", () => {
  assert.equal(tagsChanged(["team:payments", "ui:verified"], ["experimental", "team:payments"]), true);
  assert.equal(tagsChanged(["team:payments", "experimental"], ["experimental", "team:payments"]), false);
});
