import test from "node:test";
import assert from "node:assert/strict";
import { createTTYUploadMessageHandler } from "./ttyUpload.js";

test("TTY upload ignores messages from another window", async () => {
  let uploads = 0;
  const handler = createTTYUploadMessageHandler({
    source: {}, instanceId: "from-props", isFile: () => true,
    uploadFiles: async () => { uploads += 1; return []; }, postInsert() {},
  });
  await handler({ source: {}, data: { type: "ah-files", files: [{}] } });
  assert.equal(uploads, 0);
});

test("TTY upload filters non-Files, uses the prop ID and inserts joined paths with a trailing space", async () => {
  const source = {};
  const files = [{ name: "one" }, { name: "two" }, { name: "invalid" }];
  const inserted = [];
  let uploadedId;
  const handler = createTTYUploadMessageHandler({
    source, instanceId: "instance-from-props", isFile: (item) => item !== files[2],
    uploadFiles: async (id, accepted) => {
      uploadedId = id;
      assert.deepEqual(accepted, files.slice(0, 2));
      return [{ path: "/uploads/one" }, { path: "/uploads/two" }];
    },
    postInsert: (text) => inserted.push(text),
  });
  await handler({ source, data: { type: "ah-files", instanceId: "hostile-id", files } });
  assert.equal(uploadedId, "instance-from-props");
  assert.deepEqual(inserted, ["/uploads/one /uploads/two "]);
});
