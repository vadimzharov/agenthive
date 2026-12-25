import test from "node:test";
import assert from "node:assert/strict";
import { addToolboxImage, deleteToolboxImage, replaceToolboxImage, setDefaultToolboxImage, toolboxImagePayload, validateToolboxImages } from "./toolboxCatalog.js";

const first = { name: "Default", repository: "repo/default", tag: "v1", isDefault: true, tools: ["git"] };
const second = { name: "Extra", repository: "repo/extra", tag: "v2", isDefault: false };

test("add, replace, default, and delete preserve one default image", () => {
  const added = addToolboxImage([first], { name: "Next", repository: "repo/next", tag: "v3" });
  assert.equal(added[1].isDefault, false);
  assert.equal(replaceToolboxImage(added, 1, { ...added[1], description: "More tools" })[1].description, "More tools");
  assert.deepEqual(setDefaultToolboxImage(added, 1).map((image) => image.isDefault), [false, true]);
  assert.deepEqual(deleteToolboxImage(added, 0).map((image) => image.isDefault), [true]);
});

test("validation matches required catalog constraints", () => {
  assert.equal(validateToolboxImages([first, second]), "");
  assert.match(validateToolboxImages([{ ...first, name: " " }]), /name is required/);
  assert.match(validateToolboxImages([first, { ...second, name: first.name }]), /Duplicate/);
  assert.match(validateToolboxImages([first, { ...second, isDefault: true }]), /exactly one/);
  assert.match(validateToolboxImages([{ ...first, tools: ["two words"] }]), /tools must be/);
  assert.equal(validateToolboxImages([]), "");
});

test("payload keeps only the API fields", () => {
  const payload = toolboxImagePayload({ ...first, id: "stable-id", toolsText: "git, jq", comment: "old", usedBy: 3, sourceBuild: "b1" });
  assert.deepEqual(Object.keys(payload).sort(), ["description", "id", "isDefault", "name", "pullCredential", "repository", "sourceBuild", "tag", "tools"]);
  assert.equal(payload.id, "stable-id");
  assert.equal(Object.hasOwn(toolboxImagePayload(first), "sourceBuild"), false);
});
