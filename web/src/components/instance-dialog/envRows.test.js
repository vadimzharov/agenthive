import { test } from "node:test";
import assert from "node:assert/strict";

// Build env-credential row data for the credentials section of InstanceDialog.
// Takes the list of attached IDs and their names, plus the loaded credentials,
// and returns an array of row objects (one per attached ID) that the renderer
// can use to decide whether a row is missing.
//
// Returns { id, name, missing, envKeys, shared, owner } for each row.
export function envRows(ids, names, envCreds) {
  return ids.map((id) => {
    const name = names[ids.indexOf(id)] || id;
    const cred = envCreds.find((c) => c.id === id);
    return {
      id,
      name,
      missing: !cred,
      envKeys: cred?.envKeys || [],
      shared: cred?.shared || false,
      owner: cred?.owner || null,
    };
  });
}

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

test("no duplicates", () => {
  const ids = ["a", "b", "a"];
  const names = ["First", "Second", "FirstAgain"];
  const creds = [{ id: "a", envKeys: ["X"], shared: false }];
  const rows = envRows(ids, names, creds);
  assert.strictEqual(rows.length, 3);
  assert.strictEqual(rows[0].id, "a");
  assert.strictEqual(rows[0].missing, false);
  assert.strictEqual(rows[1].id, "b");
  assert.strictEqual(rows[1].missing, true);
  assert.strictEqual(rows[2].id, "a");
  assert.strictEqual(rows[2].missing, false);
});

test("shared credential shows owner", () => {
  const ids = ["s1"];
  const names = ["SharedCred"];
  const creds = [{ id: "s1", envKeys: ["K"], shared: true, owner: "admin" }];
  assert.deepStrictEqual(envRows(ids, names, creds), [
    { id: "s1", name: "SharedCred", missing: false, envKeys: ["K"], shared: true, owner: "admin" },
  ]);
});
