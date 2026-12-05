import test from "node:test";
import assert from "node:assert/strict";
import { updateTagsDraft } from "./TagsField.jsx";

test("tag draft keeps the user's in-progress spelling while emitting normalized tags", () => {
  let emitted;
  const draft = "Team:Payments, Exper";
  const result = updateTagsDraft(draft, (tags) => { emitted = tags; });
  assert.equal(result.error, "");
  assert.equal(draft, "Team:Payments, Exper");
  assert.deepEqual(emitted, ["team:payments", "exper"]);
});
