import test from "node:test";
import assert from "node:assert/strict";
import { restoreUploadId } from "./restoreUpload.js";

test("restoreUploadId returns the pending upload's server ID", () => {
  assert.equal(restoreUploadId({ id: "upload-123" }), "upload-123");
});

test("restoreUploadId returns null when there is no pending upload", () => {
  assert.equal(restoreUploadId(null), null);
});
