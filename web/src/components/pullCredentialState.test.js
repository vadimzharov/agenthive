import test from "node:test";
import assert from "node:assert/strict";
import { pullCredentialIsUnknown } from "./pullCredentialState.js";

test("an empty pull credential is not unknown", () => {
  assert.equal(pullCredentialIsUnknown("", []), false);
});

test("a listed pull credential is selectable", () => {
  assert.equal(pullCredentialIsUnknown("cred-1", [{ id: "cred-1" }]), false);
});

test("a deleted or no longer eligible credential stays visible as unknown", () => {
  assert.equal(pullCredentialIsUnknown("cred-old", [{ id: "cred-current" }]), true);
});
