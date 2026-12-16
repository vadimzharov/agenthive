import test from "node:test";
import assert from "node:assert/strict";
import { buildOwnerSuggestions, loadOwnerSuggestions } from "./ownerSuggestions.js";

test("owner suggestions include named sign-in owners and Unowned, without duplicates", () => {
  assert.deepEqual(buildOwnerSuggestions([
    { subject: "local:alice", canSignIn: true, name: "Alice", email: "alice@example.test" },
    { subject: "jwt:issuer#bob", canSignIn: true },
    { subject: "local:locked", canSignIn: false },
    { subject: "none:", canSignIn: true },
    { subject: "local:alice", canSignIn: true, name: "Alice", email: "alice@example.test" },
  ]), [
    { subject: "none:", label: "Unowned" },
    { subject: "local:alice", label: "Alice · alice@example.test" },
    { subject: "jwt:issuer#bob", label: "bob" },
  ]);
});

test("owner list failure leaves no suggestions", async () => {
  assert.deepEqual(await loadOwnerSuggestions(async () => { throw new Error("offline"); }), []);
});
