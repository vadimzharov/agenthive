import test from "node:test";
import assert from "node:assert/strict";
import { baseToolboxPayload, changedLines, validateRecipe } from "./recipeLogic.js";

test("marks added and modified Dockerfile lines", () => {
  assert.deepEqual([...changedLines("FROM alpine\nRUN old", "FROM alpine\nRUN new\nCMD app")], [2, 3]);
});
test("maps base toolbox form values to API shapes", () => {
  assert.deepEqual(baseToolboxPayload("builtin"), { source: "builtin" });
  assert.deepEqual(baseToolboxPayload("catalog", { catalogEntry: "tools" }), { source: "catalog", catalogEntry: "tools" });
  assert.deepEqual(baseToolboxPayload("image", { image: "alpine:3.24", pullCredential: "cred-1" }), { source: "image", image: "alpine:3.24", pullCredential: "cred-1" });
});
test("validates recipe names and repository segments", () => {
  assert.equal(validateRecipe("my-tools", "agent-tools"), "");
  assert.match(validateRecipe("Bad Name", "agent-tools"), /Name/);
  assert.match(validateRecipe("my-tools", "Team/path"), /Repository/);
});
