import { test } from "node:test";
import assert from "node:assert/strict";
import { envRows } from "./envRows.js";

test("known credential", () => {
  const ids = ["abc"];
  const names = ["MySecret"];
  const creds = [{ id: "abc", envKeys: ["FOO", "BAR"], shared: false }];
  assert.deepStrictEqual(envRows(ids, names, creds), [
    { id: "abc", name: "MySecret", missing: false, envKeys: ["FOO", "BAR"], shared: false, owner: null },
  ]);
});

test("missing credential with known name", () => {
  const ids = ["abc", "def"];
  const names = ["MySecret", "Gone"];
  const creds = [{ id: "abc", envKeys: ["FOO"], shared: false }];
  assert.deepStrictEqual(envRows(ids, names, creds), [
    { id: "abc", name: "MySecret", missing: false, envKeys: ["FOO"], shared: false, owner: null },
    { id: "def", name: "Gone", missing: true, envKeys: [], shared: false, owner: null },
  ]);
});

test("missing credential with only an ID", () => {
  const ids = ["xyz"];
  const names = [""];
  const creds = [];
  assert.deepStrictEqual(envRows(ids, names, creds), [
    { id: "xyz", name: "xyz", missing: true, envKeys: [], shared: false, owner: null },
  ]);
});

test("one row per ID from a spec", () => {
  const ids = ["cred-1", "cred-2"];
  const names = ["ProdSecret", "DevSecret"];
  const creds = [
    { id: "cred-1", envKeys: ["KEY_1"], shared: false },
    { id: "cred-2", envKeys: ["KEY_2"], shared: false },
  ];
  const rows = envRows(ids, names, creds);
  assert.strictEqual(rows.length, 2);
  assert.strictEqual(rows[0].id, "cred-1");
  assert.strictEqual(rows[0].missing, false);
  assert.strictEqual(rows[1].id, "cred-2");
  assert.strictEqual(rows[1].missing, false);
});

test("shared credential shows owner", () => {
  const ids = ["s1"];
  const names = ["SharedCred"];
  const creds = [{ id: "s1", envKeys: ["K"], shared: true, owner: "admin" }];
  assert.deepStrictEqual(envRows(ids, names, creds), [
    { id: "s1", name: "SharedCred", missing: false, envKeys: ["K"], shared: true, owner: "admin" },
  ]);
});
