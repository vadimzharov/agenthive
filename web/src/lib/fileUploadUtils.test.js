import test from "node:test";
import assert from "node:assert/strict";
import { cleanSubpath, previewUploadPath, quoteTerminalPath, uploadsDirectory } from "./fileUploadUtils.js";
import { setAgentDefinitionsForTests } from "./agentDefinitions.js";

test("subpath preview normalizes relative folders and rejects unsafe paths", () => {
  setAgentDefinitionsForTests([
    { agentType: "opencode", paths: { uploads: "/home/opencode/.local/share/opencode/agenthive-uploads" } },
    { agentType: "claude", paths: { uploads: "/home/claude/.cache/agenthive-uploads" } },
  ]);
  assert.equal(cleanSubpath("repo/./testdata"), "repo/testdata");
  assert.equal(previewUploadPath("workspace", "repo/testdata", "photo.png"), "/workspace/repo/testdata/photo.png");
  assert.equal(uploadsDirectory("opencode"), "/home/opencode/.local/share/opencode/agenthive-uploads");
  assert.equal(previewUploadPath("uploads", "", "<file>", "", uploadsDirectory("claude")), "/home/claude/.cache/agenthive-uploads/<generated-name>");
  for (const value of ["../x", "/etc", "a/../../b", ".git/hooks", "x/".repeat(10) + "last", "x".repeat(201)]) assert.throws(() => cleanSubpath(value));
});

test("terminal paths quote names containing shell metacharacters", () => {
  assert.equal(quoteTerminalPath("/workspace/a.png"), "/workspace/a.png");
  assert.equal(quoteTerminalPath("/workspace/my repo/a.png"), "'/workspace/my repo/a.png'");
  assert.equal(quoteTerminalPath("/tmp/it's.txt"), "'/tmp/it'\\''s.txt'");
});
