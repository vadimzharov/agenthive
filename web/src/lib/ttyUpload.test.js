import test from "node:test";
import assert from "node:assert/strict";
import { createTTYUploadMessageHandler } from "./ttyUpload.js";

test("TTY upload ignores messages from another window", async () => {
  let uploads = 0;
  const handler = createTTYUploadMessageHandler({
    getSource: () => ({}), instanceId: "from-props", isFile: () => true,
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
    getSource: () => source, instanceId: "instance-from-props", isFile: (item) => item !== files[2],
    uploadFiles: async (id, accepted) => {
      uploadedId = id;
      assert.deepEqual(accepted, files.slice(0, 2));
      return [{ path: "/home/claude/.cache/agenthive-uploads/one" }, { path: "/home/claude/.cache/agenthive-uploads/two" }];
    },
    postInsert: (text) => inserted.push(text),
  });
  await handler({ source, data: { type: "ah-files", instanceId: "hostile-id", files } });
  assert.equal(uploadedId, "instance-from-props");
  assert.deepEqual(inserted, ["/home/claude/.cache/agenthive-uploads/one /home/claude/.cache/agenthive-uploads/two "]);
});

test("TTY upload reads the iframe source on each message (iframe appears after mount)", async () => {
  let current; // no iframe yet: the agent is still provisioning
  let uploads = 0;
  const handler = createTTYUploadMessageHandler({
    getSource: () => current, instanceId: "id", isFile: () => true,
    uploadFiles: async () => { uploads += 1; return [{ path: "/home/claude/.cache/agenthive-uploads/a" }]; }, postInsert() {},
  });
  await handler({ source: undefined, data: { type: "ah-files", files: [{}] } });
  assert.equal(uploads, 0, "no iframe: nothing matches, not even an undefined source");
  current = {}; // the terminal iframe is rendered now
  await handler({ source: current, data: { type: "ah-files", files: [{}] } });
  assert.equal(uploads, 1);
});
