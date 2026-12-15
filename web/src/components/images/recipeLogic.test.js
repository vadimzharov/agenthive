import test from "node:test";
import assert from "node:assert/strict";
import { baseToolboxPayload, baseToolboxSourceValue, changedLines, validateRecipe } from "./recipeLogic.js";
import { buildOwnerLabel } from "./buildLogic.js";

test("marks added and modified Dockerfile lines", () => {
  assert.deepEqual(
    [...changedLines("FROM alpine\nRUN old", "FROM alpine\nRUN new\nCMD app")],
    [2, 3],
  );
});
test("maps base toolbox form values to API shapes", () => {
  assert.deepEqual(baseToolboxPayload("builtin"), { source: "builtin" });
  assert.deepEqual(baseToolboxPayload("none"), { source: "" });
  assert.deepEqual(baseToolboxPayload("catalog", { catalogEntry: "tools" }), {
    source: "catalog",
    catalogEntry: "tools",
  });
  assert.deepEqual(
    baseToolboxPayload("image", {
      image: "alpine:3.24",
      pullCredential: "cred-1",
    }),
    { source: "image", image: "alpine:3.24", pullCredential: "cred-1" },
  );
});
test("maps an empty base toolbox source to the None option", () => {
  assert.equal(baseToolboxSourceValue(""), "none");
  assert.equal(baseToolboxSourceValue(undefined), "builtin");
  assert.equal(baseToolboxSourceValue("builtin"), "builtin");
});
test("validates recipe names and repository segments", () => {
  assert.equal(validateRecipe("my-tools", "agent-tools"), "");
  assert.match(validateRecipe("Bad Name", "agent-tools"), /Name/);
  assert.match(validateRecipe("my-tools", "Team/path"), /Repository/);
});

test("changed line numbers stay aligned for long Dockerfiles", () => {
  const saved = Array.from({ length: 163 }, (_, index) => `RUN echo ${index}`).join("\n");
  const current = saved.replace("RUN echo 162", "RUN echo changed");
  assert.deepEqual([...changedLines(saved, current)], [163]);
});

test("build owner labels hide the auth-none subject and show local usernames", () => {
  assert.equal(buildOwnerLabel("none:"), "—");
  assert.equal(buildOwnerLabel("local:alice"), "alice");
});
