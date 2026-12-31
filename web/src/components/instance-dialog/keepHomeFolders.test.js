import test from "node:test";
import assert from "node:assert/strict";
import { validateKeepHomeFolders, keepHomeFolderResolvedPath } from "./keepHomeFolders.js";

test("validateKeepHomeFolders: empty list is valid", () => {
  assert.deepEqual(validateKeepHomeFolders([], false), []);
});

test("validateKeepHomeFolders: ready-made folders are valid", () => {
  assert.deepEqual(validateKeepHomeFolders([".config", ".local"], false), []);
});

test("validateKeepHomeFolders: custom folders are valid", () => {
  assert.deepEqual(validateKeepHomeFolders([".aws", ".npm-global"], false), []);
});

test("validateKeepHomeFolders: empty folder name is rejected", () => {
  const errors = validateKeepHomeFolders([""], false);
  assert.ok(errors.some((e) => e.includes("required")));
});

test("validateKeepHomeFolders: absolute path is rejected", () => {
  const errors = validateKeepHomeFolders(["/etc/passwd"], false);
  assert.ok(errors.some((e) => e.includes("relative")));
});

test("validateKeepHomeFolders: tilde path is rejected", () => {
  const errors = validateKeepHomeFolders(["~/.foo"], false);
  assert.ok(errors.some((e) => e.includes("relative")));
});

test("validateKeepHomeFolders: .. segment is rejected", () => {
  const errors = validateKeepHomeFolders([".foo/../bar"], false);
  assert.ok(errors.some((e) => e.includes("invalid segments")));
});

test("validateKeepHomeFolders: . segment is rejected", () => {
  const errors = validateKeepHomeFolders([".foo/./bar"], false);
  assert.ok(errors.some((e) => e.includes("invalid segments")));
});

test("validateKeepHomeFolders: empty segments are rejected", () => {
  const errors = validateKeepHomeFolders([".foo//bar"], false);
  assert.ok(errors.some((e) => e.includes("empty segments")));
});

test("validateKeepHomeFolders: too many custom folders", () => {
  const errors = validateKeepHomeFolders([".a", ".b", ".c", ".d", ".e"], true);
  assert.ok(errors.some((e) => e.includes("At most")));
});

test("validateKeepHomeFolders: exactly 4 custom + 2 ready-made is ok", () => {
  const errors = validateKeepHomeFolders([".config", ".local", ".a", ".b", ".c", ".d"], false);
  assert.ok(!errors.some((e) => e.includes("At most")));
});

test("validateKeepHomeFolders: duplicate entries", () => {
  const errors = validateKeepHomeFolders([".aws", ".aws"], false);
  assert.ok(errors.some((e) => e.includes("already in the list")));
});

test("validateKeepHomeFolders: overlapping entries", () => {
  const errors = validateKeepHomeFolders([".foo", ".foo/bar"], false);
  assert.ok(errors.some((e) => e.includes("overlap")));
});

test("validateKeepHomeFolders: overlapping entries reversed", () => {
  const errors = validateKeepHomeFolders([".foo/bar", ".foo"], false);
  assert.ok(errors.some((e) => e.includes("overlap")));
});

test("validateKeepHomeFolders: too long name", () => {
  const long = "a".repeat(201);
  const errors = validateKeepHomeFolders([long], false);
  assert.ok(errors.some((e) => e.includes("too long")));
});

test("keepHomeFolderResolvedPath: basic", () => {
  assert.equal(keepHomeFolderResolvedPath(".config", "/home/agent"), "/home/agent/.config");
});

test("keepHomeFolderResolvedPath: default home", () => {
  assert.equal(keepHomeFolderResolvedPath(".aws"), "/home/<agent>/.aws");
});

test("keepHomeFolderResolvedPath: null home", () => {
  assert.equal(keepHomeFolderResolvedPath(".foo", null), "/home/<agent>/.foo");
});
