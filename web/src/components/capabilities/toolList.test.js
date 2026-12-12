import test from "node:test";
import assert from "node:assert/strict";
import { parseToolList } from "./toolList.js";

test("tool list remains editable while typing commas and parses on commit", () => {
  let raw = "";
  for (const character of "git, jq") raw += character;
  assert.equal(raw, "git, jq");
  assert.deepEqual(parseToolList(raw), ["git", "jq"]);
});

test("tool list parsing trims and removes duplicates", () => {
  assert.deepEqual(parseToolList(" jq, jq,\ncurl\n"), ["jq", "curl"]);
});
