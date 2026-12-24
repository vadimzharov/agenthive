import test from "node:test";
import assert from "node:assert/strict";
import { mergeAttachedCredentials } from "./credentialPicker.js";

test("attached credentials absent from attachable list remain selectable once", () => {
  const available = [{ id: "own", name: "Own", kind: "ssh" }];
  const refs = [
    { id: "own", name: "Own", kind: "ssh", state: "available" },
    { id: "alice-key", name: "Alice key", kind: "ssh", state: "notShared" },
    { id: "alice-env", name: "Alice env", kind: "env", state: "available", envKeys: ["TOKEN"] },
    { id: "unknown-env", name: "Unknown env", kind: "env", state: "notShared" },
    { id: "deleted", name: "deleted", kind: "ssh", state: "deleted" },
  ];
  assert.deepEqual(mergeAttachedCredentials(available, refs), [
    { id: "own", name: "Own", kind: "ssh" },
    {
      id: "alice-key", name: "Alice key", kind: "ssh", owner: null, shared: false,
      envKeys: [], reservedKeys: [], registryServer: "", fileName: "", envVar: "", description: "",
    },
    {
      id: "alice-env", name: "Alice env", kind: "env", owner: null, shared: false,
      envKeys: ["TOKEN"], reservedKeys: [], registryServer: "", fileName: "", envVar: "", description: "",
    },
    {
      id: "unknown-env", name: "Unknown env", kind: "env", owner: null, shared: false,
      envKeys: null, reservedKeys: [], registryServer: "", fileName: "", envVar: "", description: "",
    },
  ]);
});

test("merge handles absent lists", () => {
  assert.deepEqual(mergeAttachedCredentials(undefined, undefined), []);
});
