import test from "node:test";
import assert from "node:assert/strict";
import { normalizeUserTags } from "./TagsField.jsx";

test("normalizes valid tags and deduplicates case variants", () => {
  assert.deepEqual(normalizeUserTags("Team:Payments, experimental, team:payments"), { tags: ["experimental", "team:payments"], error: "" });
});

test("rejects reserved and conflicting keys", () => {
  assert.match(normalizeUserTags("type:claude").error, /reserved/);
  assert.match(normalizeUserTags("team:one, team:two").error, /one value/);
});
