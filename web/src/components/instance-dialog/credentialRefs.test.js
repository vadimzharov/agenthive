import assert from "node:assert/strict";
import test from "node:test";
import { classifyCredentialRefs, credentialRefState } from "./credentialRefs.js";

test("credential reference states distinguish attached, unshared, and deleted", () => {
  const refs = [
    { id: "one", kind: "env", state: "available" },
    { id: "two", kind: "env", state: "notShared" },
    { id: "three", kind: "env", state: "deleted" },
  ];
  assert.equal(credentialRefState(refs, "env", "one", false), "available");
  assert.equal(credentialRefState(refs, "env", "two", true), "notShared");
  assert.equal(credentialRefState(refs, "env", "three", true), "deleted");
  assert.equal(credentialRefState([], "env", "legacy", true), "available");
  assert.deepEqual(classifyCredentialRefs(refs, "env", ["one", "two", "three"], []), [
    { id: "one", state: "available" },
    { id: "two", state: "notShared" },
    { id: "three", state: "deleted" },
  ]);
});
