import test from "node:test";
import assert from "node:assert/strict";
import { addToolboxImage, replaceToolboxImageByID, setDefaultToolboxImageByID, deleteToolboxImageByID, toolboxImagePayload, validateToolboxImages, saveToolboxChange } from "./toolboxCatalog.js";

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

// ---------- saveToolboxChange (issue #1355) ----------

const makeSaveOpts = (saveFn, loadFn) => ({
  setHarnessToolImagesWithETag: saveFn,
  getHarnessToolImagesWithETag: loadFn,
  imagePayload: (img) => ({ ...img }),
  validateToolboxImages: (imgs) => validateToolboxImages(imgs),
});

const saved1 = [{ ...withIDs[0], tag: "v1-saved" }, { ...withIDs[1] }];
const saved2 = [{ ...withIDs[0], tag: "v1-saved" }, { ...withIDs[1], tag: "v2-saved" }];

test("saveToolboxChange: success keeps new ETag", async () => {
  let receivedEtag = null;
  const opts = makeSaveOpts(
    async (payload, etag) => { receivedEtag = etag; return { images: saved1, etag: '"new-etag"' }; },
    async () => ({ images: withIDs, etag: '"old"' }),
  );
  const result = await saveToolboxChange({
    ...opts,
    images: withIDs,
    etag: '"old"',
    next: saved1,
    editingImageId: "id-1",
  });
  assert.equal(result.outcome, "saved");
  assert.equal(result.etag, '"new-etag"');
  assert.equal(receivedEtag, '"old"');
});

test("saveToolboxChange: conflict returns reloaded list and ETag", async () => {
  let callCount = 0;
  const opts = makeSaveOpts(
    async () => {
      callCount++;
      const err = new Error("catalog changed");
      err.status = 412;
      throw err;
    },
    async () => ({ images: saved2, etag: '"conflict-etag"' }),
  );
  const result = await saveToolboxChange({
    ...opts,
    images: withIDs,
    etag: '"old"',
    next: saved1,
    editingImageId: "id-1",
  });
  assert.equal(result.outcome, "conflict");
  assert.equal(result.etag, '"conflict-etag"');
  assert.equal(result.images[0].tag, "v1-saved");
  // freshImage should be the reloaded entry for id-1
  assert.equal(result.freshImage.id, "id-1");
  assert.equal(result.freshImage.tag, "v1-saved");
});

test("saveToolboxChange: conflict with entry deleted returns null freshImage", async () => {
  const opts = makeSaveOpts(
    async () => {
      const err = new Error("catalog changed");
      err.status = 412;
      throw err;
    },
    async () => ({ images: [{ ...withIDs[1] }], etag: '"after-delete"' }),
  );
  const result = await saveToolboxChange({
    ...opts,
    images: withIDs,
    etag: '"old"',
    next: saved1,
    editingImageId: "id-1",
  });
  assert.equal(result.outcome, "conflict");
  assert.equal(result.freshImage, null);
});

test("saveToolboxChange: conflict while adding (no ID) sets freshImage to null", async () => {
  const opts = makeSaveOpts(
    async () => {
      const err = new Error("catalog changed");
      err.status = 412;
      throw err;
    },
    async () => ({ images: withIDs, etag: '"conflict-etag"' }),
  );
  const result = await saveToolboxChange({
    ...opts,
    images: withIDs,
    etag: '"old"',
    next: [{ ...withIDs[0], tag: "v1-saved" }],
    editingImageId: null,
  });
  assert.equal(result.outcome, "conflict");
  assert.equal(result.freshImage, null);
});

test("saveToolboxChange: retry after conflict succeeds", async () => {
  let callCount = 0;
  const opts = makeSaveOpts(
    async (payload, etag) => {
      callCount++;
      if (callCount === 1) {
        const err = new Error("catalog changed");
        err.status = 412;
        throw err;
      }
      return { images: saved2, etag: '"retry-etag"' };
    },
    async () => ({ images: saved2, etag: '"conflict-etag"' }),
  );
  // First call — conflict.
  let result = await saveToolboxChange({
    ...opts,
    images: withIDs,
    etag: '"old"',
    next: saved1,
    editingImageId: "id-1",
  });
  assert.equal(result.outcome, "conflict");
  // Retry with fresh data.
  result = await saveToolboxChange({
    ...opts,
    images: result.images,
    etag: result.etag,
    next: saved2,
    editingImageId: "id-1",
  });
  assert.equal(result.outcome, "saved");
  assert.equal(result.etag, '"retry-etag"');
});

test("saveToolboxChange: validation error throws", async () => {
  const opts = makeSaveOpts(async () => {}, async () => {});
  await assert.rejects(
    saveToolboxChange({
      ...opts,
      images: withIDs,
      etag: '"old"',
      next: [{ ...withIDs[0], name: "" }],
      editingImageId: "id-1",
    }),
    /name is required/,
  );
});
