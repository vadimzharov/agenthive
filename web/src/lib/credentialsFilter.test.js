import test from "node:test";
import assert from "node:assert/strict";
import {
  filterCredentials,
  readCredentialFilter,
  writeCredentialFilter,
  credentialFilterKey,
  credentialKindFilterKey,
  readCredentialKindFilter,
  writeCredentialKindFilter,
  filterCredentialsByAccessAndKind,
} from "./credentialsFilter.js";

// --- filterCredentials ---

test('filterCredentials with "all" returns all credentials', () => {
  const creds = [
    { id: "1", name: "a", shared: true },
    { id: "2", name: "b", shared: false },
    { id: "3", name: "c", shared: false },
  ];
  assert.deepEqual(filterCredentials(creds, "all"), creds);
});

test('filterCredentials with "shared" keeps only shared credentials', () => {
  const creds = [
    { id: "1", name: "shared1", shared: true },
    { id: "2", name: "personal1", shared: false },
    { id: "3", name: "shared2", shared: true },
    { id: "4", name: "personal2", shared: false },
  ];
  assert.deepEqual(
    filterCredentials(creds, "shared").map((c) => c.name),
    ["shared1", "shared2"],
  );
});

test('filterCredentials with "personal" keeps non-shared credentials', () => {
  const creds = [
    { id: "1", name: "shared1", shared: true },
    { id: "2", name: "personal1", shared: false },
    { id: "3", name: "personal2", shared: false },
  ];
  assert.deepEqual(
    filterCredentials(creds, "personal").map((c) => c.name),
    ["personal1", "personal2"],
  );
});

test("filterCredentials handles empty list", () => {
  assert.deepEqual(filterCredentials([], "shared"), []);
  assert.deepEqual(filterCredentials([], "personal"), []);
});

test("filterCredentials with invalid filter returns all", () => {
  const creds = [
    { id: "1", name: "a", shared: true },
    { id: "2", name: "b", shared: false },
  ];
  assert.deepEqual(filterCredentials(creds, "invalid"), creds);
  assert.deepEqual(filterCredentials(creds, ""), creds);
  assert.deepEqual(filterCredentials(creds, null), creds);
});

test("filterCredentials: admin sees other users personal credentials as personal", () => {
  // An admin can see credentials owned by other users.  Those credentials
  // are NOT shared (shared === false), so they appear under "Personal", not
  // "Shared".
  const creds = [
    { id: "1", name: "alice-personal", owner: "local:alice", shared: false },
    { id: "2", name: "bob-personal", owner: "local:bob", shared: false },
    { id: "3", name: "admin-shared", owner: "local:admin", shared: true },
  ];
  assert.deepEqual(
    filterCredentials(creds, "personal").map((c) => c.name),
    ["alice-personal", "bob-personal"],
  );
  assert.deepEqual(
    filterCredentials(creds, "shared").map((c) => c.name),
    ["admin-shared"],
  );
});

// --- credentialFilterKey ---

test("credentialFilterKey produces per-user keys", () => {
  assert.equal(
    credentialFilterKey("local:alice"),
    "agenthive.credentials.accessFilter.local:alice",
  );
  assert.equal(
    credentialFilterKey("jwt:https://example.com#bob"),
    "agenthive.credentials.accessFilter.jwt:https://example.com#bob",
  );
  assert.equal(
    credentialFilterKey(undefined),
    "agenthive.credentials.accessFilter.none:",
  );
});

// --- readCredentialFilter ---

test("readCredentialFilter defaults to all for missing key", () => {
  const storage = { getItem: () => null, setItem: () => {} };
  assert.equal(readCredentialFilter("local:alice", storage), "all");
});

test("readCredentialFilter reads stored value", () => {
  const values = new Map();
  const storage = {
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, val) => values.set(key, val),
  };
  writeCredentialFilter("local:alice", "shared", storage);
  assert.equal(readCredentialFilter("local:alice", storage), "shared");
});

test("readCredentialFilter rejects invalid stored value", () => {
  const storage = { getItem: () => "invalid", setItem: () => {} };
  assert.equal(readCredentialFilter("local:alice", storage), "all");
});

test("per-user keys do not collide", () => {
  const values = new Map();
  const storage = {
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, val) => values.set(key, val),
  };
  writeCredentialFilter("local:alice", "shared", storage);
  writeCredentialFilter("local:bob", "personal", storage);
  assert.equal(readCredentialFilter("local:alice", storage), "shared");
  assert.equal(readCredentialFilter("local:bob", storage), "personal");
});

test("throwing storage falls back to all", () => {
  const storage = {
    getItem() { throw new Error("storage unavailable"); },
    setItem() { throw new Error("storage unavailable"); },
  };
  assert.equal(readCredentialFilter("local:alice", storage), "all");
  assert.doesNotThrow(() => writeCredentialFilter("local:alice", "shared", storage));
});

// --- writeCredentialFilter ---

test("writeCredentialFilter rejects invalid filter values", () => {
  const values = new Map();
  const storage = {
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, val) => values.set(key, val),
  };
  writeCredentialFilter("local:alice", "invalid", storage);
  assert.equal(values.size, 0);
});

test("writeCredentialFilter persists valid values", () => {
  const values = new Map();
  const storage = {
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, val) => values.set(key, val),
  };
  writeCredentialFilter("local:alice", "personal", storage);
  assert.equal(readCredentialFilter("local:alice", storage), "personal");
  writeCredentialFilter("local:alice", "all", storage);
  assert.equal(readCredentialFilter("local:alice", storage), "all");
});

test("kind filter combines with access filtering", () => {
  const creds = [
    { id: "1", kind: "ssh", shared: true },
    { id: "2", kind: "env", shared: true },
    { id: "3", kind: "ssh", shared: false },
  ];
  assert.deepEqual(filterCredentialsByAccessAndKind(creds, "shared", "ssh"), [creds[0]]);
  assert.deepEqual(filterCredentialsByAccessAndKind(creds, "all", "env"), [creds[1]]);
});

test("kind filter preference is stored per user and validates values", () => {
  const values = new Map();
  const storage = { getItem: (key) => values.get(key) ?? null, setItem: (key, value) => values.set(key, value) };
  writeCredentialKindFilter("local:alice", "registry", storage);
  writeCredentialKindFilter("local:bob", "file", storage);
  assert.equal(readCredentialKindFilter("local:alice", storage), "registry");
  assert.equal(readCredentialKindFilter("local:bob", storage), "file");
  assert.equal(credentialKindFilterKey("local:alice"), "agenthive.credentials.kindFilter.local:alice");
  writeCredentialKindFilter("local:alice", "invalid", storage);
  assert.equal(readCredentialKindFilter("local:alice", storage), "registry");
});
