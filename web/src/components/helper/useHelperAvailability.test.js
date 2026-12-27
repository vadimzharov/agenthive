import test from "node:test";
import assert from "node:assert/strict";
import { api } from "../../lib/api.js";
import { getHelperAvailability, refreshHelperAvailability } from "../../lib/helper/availability.js";
import { helperCanBeOpened } from "./useHelperAvailability.js";

test("helper availability uses the same visibility rule for users and admins", () => {
  assert.equal(helperCanBeOpened(null, true), false);
  assert.equal(helperCanBeOpened({ available: true }, false), true);
  assert.equal(helperCanBeOpened({ available: false, reason: "helper_stopped" }, false), true);
  assert.equal(helperCanBeOpened({ available: false, reason: "not_configured" }, false), false);
  assert.equal(helperCanBeOpened({ available: false, reason: "not_configured" }, true), true);
});

test("a settings save queues one availability refresh after the current request", async () => {
  const originalGetHelper = api.getHelper;
  const resolvers = [];
  api.getHelper = () => new Promise((resolve) => resolvers.push(resolve));
  try {
    const current = refreshHelperAvailability();
    const afterSave = refreshHelperAvailability({ afterCurrent: true });
    assert.equal(resolvers.length, 1);

    resolvers[0]({ available: false, reason: "not_configured" });
    await current;
    assert.equal(resolvers.length, 2);

    resolvers[1]({ available: true });
    await afterSave;
    assert.deepEqual(getHelperAvailability(), { available: true });
  } finally {
    api.getHelper = originalGetHelper;
  }
});
