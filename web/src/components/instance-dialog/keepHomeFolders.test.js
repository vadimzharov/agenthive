import test from "node:test";
import assert from "node:assert/strict";
import { normalizeKeepHomeFolder, validateKeepHomeFolders, keepHomeFolderResolvedPath, READY_MADE, MAX_CUSTOM } from "./keepHomeFolders.js";

// --- normalizeKeepHomeFolder ---

test("normalizeKeepHomeFolder: .foo stays .foo", () => {
  assert.deepEqual(normalizeKeepHomeFolder(".foo"), { folder: ".foo" });
});

test("normalizeKeepHomeFolder: .foo/ stays .foo", () => {
  assert.deepEqual(normalizeKeepHomeFolder(".foo/"), { folder: ".foo" });
});

test("normalizeKeepHomeFolder: ~/.foo becomes .foo", () => {
  assert.deepEqual(normalizeKeepHomeFolder("~/.foo"), { folder: ".foo" });
});

test("normalizeKeepHomeFolder: /home/agent/.foo becomes .foo", () => {
  assert.deepEqual(normalizeKeepHomeFolder("/home/agent/.foo", "/home/agent"), { folder: ".foo" });
});

test("normalizeKeepHomeFolder: work stays work", () => {
  assert.deepEqual(normalizeKeepHomeFolder("work"), { folder: "work" });
});

test("normalizeKeepHomeFolder: /etc is rejected", () => {
  const result = normalizeKeepHomeFolder("/etc");
  assert.ok(result.error);
});

test("normalizeKeepHomeFolder: ~ is rejected", () => {
  const result = normalizeKeepHomeFolder("~");
  assert.ok(result.error);
});

test("normalizeKeepHomeFolder: /home/agent with same home is rejected", () => {
  const result = normalizeKeepHomeFolder("/home/agent", "/home/agent");
  assert.ok(result.error);
});

test("normalizeKeepHomeFolder: .. segment is rejected", () => {
  const result = normalizeKeepHomeFolder("work/../.bashrc");
  assert.ok(result.error && result.error.includes(".."));
});

test("normalizeKeepHomeFolder: ~/.foo/../bar is rejected", () => {
  const result = normalizeKeepHomeFolder("~/.foo/../bar");
  assert.ok(result.error && result.error.includes(".."));
});

test("normalizeKeepHomeFolder: . segment is rejected", () => {
  const result = normalizeKeepHomeFolder(".foo/./bar");
  assert.ok(result.error);
});

test("normalizeKeepHomeFolder: empty segments are rejected", () => {
  const result = normalizeKeepHomeFolder(".foo//bar");
  assert.ok(result.error);
});

test("normalizeKeepHomeFolder: empty input", () => {
  const result = normalizeKeepHomeFolder("");
  assert.ok(result.error && result.error.includes("required"));
});

test("normalizeKeepHomeFolder: too long", () => {
  const result = normalizeKeepHomeFolder("a".repeat(201));
  assert.ok(result.error && result.error.includes("too long"));
});

test("normalizeKeepHomeFolder: default home", () => {
  assert.deepEqual(normalizeKeepHomeFolder("/home/<agent>/.config"), { folder: ".config" });
});

// --- validateKeepHomeFolders ---

test("validateKeepHomeFolders: empty list is valid", () => {
  assert.deepEqual(validateKeepHomeFolders([]), []);
});

test("validateKeepHomeFolders: ready-made folders are valid", () => {
  assert.deepEqual(validateKeepHomeFolders([".config", ".local"]), []);
});

test("validateKeepHomeFolders: custom folders are valid", () => {
  assert.deepEqual(validateKeepHomeFolders([".aws", ".npm-global"]), []);
});

test("validateKeepHomeFolders: too many custom folders", () => {
  const errors = validateKeepHomeFolders([".a", ".b", ".c", ".d", ".e"]);
  assert.ok(errors.some((e) => e.includes("At most")));
});

test("validateKeepHomeFolders: exactly 4 custom + 2 ready-made is ok", () => {
  const errors = validateKeepHomeFolders([".config", ".local", ".a", ".b", ".c", ".d"]);
  assert.ok(!errors.some((e) => e.includes("At most")));
});

test("validateKeepHomeFolders: duplicate entries", () => {
  const errors = validateKeepHomeFolders([".aws", ".aws"]);
  assert.ok(errors.some((e) => e.includes("already in the list")));
});

test("validateKeepHomeFolders: overlapping entries", () => {
  const errors = validateKeepHomeFolders([".foo", ".foo/bar"]);
  assert.ok(errors.some((e) => e.includes("overlap")));
});

test("validateKeepHomeFolders: overlapping entries reversed", () => {
  const errors = validateKeepHomeFolders([".foo/bar", ".foo"]);
  assert.ok(errors.some((e) => e.includes("overlap")));
});

test("validateKeepHomeFolders: duplicate is not also reported as overlap", () => {
  const errors = validateKeepHomeFolders([".aws", ".aws"]);
  assert.ok(errors.some((e) => e.includes("already in the list")));
  assert.ok(!errors.some((e) => e.includes("overlap")));
});

// --- keepHomeFolderResolvedPath ---

test("keepHomeFolderResolvedPath: basic", () => {
  assert.equal(keepHomeFolderResolvedPath(".config", "/home/agent"), "/home/agent/.config");
});

test("keepHomeFolderResolvedPath: default home", () => {
  assert.equal(keepHomeFolderResolvedPath(".aws"), "/home/<agent>/.aws");
});

test("keepHomeFolderResolvedPath: null home", () => {
  assert.equal(keepHomeFolderResolvedPath(".foo", null), "/home/<agent>/.foo");
});

// --- exports ---

test("READY_MADE and MAX_CUSTOM are exported", () => {
  assert.deepEqual(READY_MADE, [".config", ".local"]);
  assert.equal(MAX_CUSTOM, 4);
});
