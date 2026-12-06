import test from "node:test";
import assert from "node:assert/strict";
import { settingValue } from "./schemaDefaults.js";

test("schema integer defaults appear when a capability form enables showDefaults", () => {
  const setting = { key: "maxChildren", type: "integer", default: "3" };
  assert.equal(settingValue(setting, {}, true), 3);
  assert.equal(settingValue(setting, {}, false), undefined);
  assert.equal(settingValue(setting, { maxChildren: 5 }, true), 5);
});
