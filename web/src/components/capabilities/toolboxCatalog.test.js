import test from "node:test";
import assert from "node:assert/strict";
import { addToolboxImage, replaceToolboxImageByID, setDefaultToolboxImageByID, deleteToolboxImageByID, toolboxImagePayload, validateToolboxImages } from "./toolboxCatalog.js";

const first = { name: "Default", repository: "repo/default", tag: "v1", isDefault: true, tools: ["git"] };
const second = { name: "Extra", repository: "repo/extra", tag: "v2", isDefault: false };

test("add, replace, default, and delete preserve one default image", () => {
  const withIDs = [{ ...first, id: "id-1" }, { ...second, id: "id-2" }];
  const added = addToolboxImage(withIDs, { name: "Next", repository: "repo/next", tag: "v3" });
  assert.equal(added[2].isDefault, false);
  assert.equal(replaceToolboxImageByID(added, "id-2", { ...added[1], description: "More tools" })[1].description, "More tools");
  assert.deepEqual(setDefaultToolboxImageByID(added, "id-2").map((image) => image.isDefault), [false, true, false]);
  assert.deepEqual(deleteToolboxImageByID(added, "id-1").map((image) => image.isDefault), [true, false]);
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

// ---------- ID-based functions (issue #1355) ----------

const withIDs = [
  { ...first, id: "id-1" },
  { ...second, id: "id-2" },
];

test("replaceToolboxImageByID finds entry by ID and replaces it", () => {
  const updated = replaceToolboxImageByID(withIDs, "id-2", { name: "Renamed", repository: "repo/extra", tag: "v3" });
  assert.equal(updated[0].name, "Default");
  assert.equal(updated[1].name, "Renamed");
  assert.equal(updated[1].id, "id-2");
});

test("replaceToolboxImageByID returns null for missing ID", () => {
  assert.equal(replaceToolboxImageByID(withIDs, "missing-id", { name: "X" }), null);
});

test("setDefaultToolboxImageByID finds entry by ID", () => {
  const updated = setDefaultToolboxImageByID(withIDs, "id-2");
  assert.equal(updated[0].isDefault, false);
  assert.equal(updated[1].isDefault, true);
});

test("setDefaultToolboxImageByID returns null for missing ID", () => {
  assert.equal(setDefaultToolboxImageByID(withIDs, "missing-id"), null);
});

test("deleteToolboxImageByID removes by ID and promotes default", () => {
  const updated = deleteToolboxImageByID(withIDs, "id-1");
  assert.equal(updated.length, 1);
  assert.equal(updated[0].id, "id-2");
  assert.equal(updated[0].isDefault, true);
});

test("deleteToolboxImageByID returns null for missing ID", () => {
  assert.equal(deleteToolboxImageByID(withIDs, "missing-id"), null);
});

test("ID-based functions work with reordered entries", () => {
  const reordered = [withIDs[1], withIDs[0]];
  assert.equal(replaceToolboxImageByID(reordered, "id-1", { ...withIDs[0], tag: "new" })[1].tag, "new");
  assert.equal(setDefaultToolboxImageByID(reordered, "id-1")[1].isDefault, true);
  assert.equal(deleteToolboxImageByID(reordered, "id-1")[0].id, "id-2");
});
