import { test } from "node:test";
import assert from "node:assert/strict";
import { clonePaths, cloneClashes } from "./clonePaths.js";

const api = { url: "git@github.com:acme/api.git" };
const charts = { url: "git@github.com:acme/infra-charts.git" };
const fork = { url: "git@github.com:someone/api.git" };

test("one repository clones straight into /workspace unless a subdirectory is asked for", () => {
  assert.deepEqual(clonePaths([api], false), ["/workspace"]);
  assert.deepEqual(clonePaths([api], true), ["/workspace/api"]);
});

test("two or more repositories each get their own folder", () => {
  assert.deepEqual(clonePaths([api, charts], false), ["/workspace/api", "/workspace/infra-charts"]);
});

test("cloneClashes names a folder two repositories would share", () => {
  assert.deepEqual(cloneClashes([api]), []);
  assert.deepEqual(cloneClashes([api, charts]), []);
  assert.deepEqual(cloneClashes([api, charts, fork]), ["api"]);
});
