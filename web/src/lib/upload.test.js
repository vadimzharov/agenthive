import test from "node:test";
import assert from "node:assert/strict";
import { uploadError, uploadFiles } from "./upload.js";

test("upload errors explain ingress, old instances, full Data volume and stopped pods", () => {
  assert.match(uploadError(413), /ingress/i);
  assert.match(uploadError(409), /Update the agent/);
  assert.match(uploadError(507), /destination volume is full/i);
  assert.match(uploadError(400, "pod not running"), /pod not running/);
});

test("oversize files are rejected using the configured limit before upload", async () => {
  const oversized = new File([new Uint8Array(11)], "large.bin");
  await assert.rejects(uploadFiles("id", [oversized], undefined, { maxBytes: 10 }), /upload limit/);
});
