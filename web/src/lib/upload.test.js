import test from "node:test";
import assert from "node:assert/strict";
import { uploadError, uploadFiles } from "./upload.js";

test("upload errors explain ingress, old instances, full Data volume and stopped pods", () => {
  assert.match(uploadError(413), /ingress/i);
  assert.match(uploadError(409), /Update and restart the agent/);
  assert.match(uploadError(507), /Data volume is full/);
  assert.match(uploadError(400, "pod not running"), /pod not running/);
});

test("oversize files are rejected before a request is sent", async () => {
  const oversized = new File([new Uint8Array(50 * 1024 * 1024 + 1)], "large.bin");
  await assert.rejects(uploadFiles("id", [oversized]), /50 MiB/);
});
