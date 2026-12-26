import test from "node:test";
import assert from "node:assert/strict";
import { helperCanBeOpened } from "./useHelperAvailability.js";

test("helper availability uses the same visibility rule for users and admins", () => {
  assert.equal(helperCanBeOpened(null, true), false);
  assert.equal(helperCanBeOpened({ available: true }, false), true);
  assert.equal(helperCanBeOpened({ available: false, reason: "helper_stopped" }, false), true);
  assert.equal(helperCanBeOpened({ available: false, reason: "not_configured" }, false), false);
  assert.equal(helperCanBeOpened({ available: false, reason: "not_configured" }, true), true);
});
