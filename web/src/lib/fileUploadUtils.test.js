import test from "node:test";
import assert from "node:assert/strict";
import { cleanSubpath, previewUploadPath, quoteTerminalPath } from "./fileUploadUtils.js";

test("subpath preview normalizes relative folders and rejects unsafe paths", () => {
  assert.equal(cleanSubpath("repo/./testdata"), "repo/testdata");
  assert.equal(previewUploadPath("workspace", "repo/testdata", "photo.png"), "/workspace/repo/testdata/photo.png");
  for (const value of ["../x", "/etc", "a/../../b", ".git/hooks", "x/".repeat(10) + "last", "x".repeat(201)]) assert.throws(() => cleanSubpath(value));
});

test("terminal paths quote names containing shell metacharacters", () => {
  assert.equal(quoteTerminalPath("/workspace/a.png"), "/workspace/a.png");
  assert.equal(quoteTerminalPath("/workspace/my repo/a.png"), "'/workspace/my repo/a.png'");
  assert.equal(quoteTerminalPath("/tmp/it's.txt"), "'/tmp/it'\\''s.txt'");
});
