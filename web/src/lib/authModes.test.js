import test from "node:test";
import assert from "node:assert/strict";
import { modeHasUsers, navItemVisible } from "./authModes.js";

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

test("auth-only navigation such as Webhooks is hidden in none mode", () => {
  const webhooks = { authOnly: true };
  assert.equal(navItemVisible(webhooks, "none", false), false);
  assert.equal(navItemVisible(webhooks, "local", false), true);
});
