import test from "node:test";
import assert from "node:assert/strict";
import { ownerLabel } from "./owner.js";

test("owner labels display local and OIDC subjects without assuming one auth method", () => {
  assert.equal(ownerLabel("local:alice"), "alice");
  assert.equal(ownerLabel("jwt:https://issuer.example#bob"), "bob");
  assert.equal(ownerLabel("none:"), "Unowned");
});
