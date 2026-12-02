import test from "node:test";
import assert from "node:assert/strict";
import { uploadError } from "./upload.js";

test("upload errors explain ingress, old instances, full Data volume and stopped pods", () => {
  assert.match(uploadError(413), /ingress/i);
  assert.match(uploadError(409), /Update the agent/);
  assert.match(uploadError(507), /Data volume is full/);
  assert.match(uploadError(400, "pod not running"), /pod not running/);
});
