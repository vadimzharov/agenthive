import test from "node:test";
import assert from "node:assert/strict";
import { modeHasUsers } from "./authModes.js";

test("modeHasUsers returns true for local, proxy, and oidc", () => {
  assert.equal(modeHasUsers("local"), true);
  assert.equal(modeHasUsers("proxy"), true);
  assert.equal(modeHasUsers("oidc"), true);
});

test("modeHasUsers returns false for none, undefined, null, empty string, and unknown values", () => {
  assert.equal(modeHasUsers("none"), false);
  assert.equal(modeHasUsers(undefined), false);
  assert.equal(modeHasUsers(null), false);
  assert.equal(modeHasUsers(""), false);
  assert.equal(modeHasUsers("unknown"), false);
});
