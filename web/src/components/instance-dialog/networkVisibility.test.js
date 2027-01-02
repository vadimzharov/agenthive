import test from "node:test";
import assert from "node:assert/strict";
import { shouldShowNetworkStep } from "./networkVisibility.js";

test("the Network step is shown with Restricted egress or the proxy", () => {
  assert.equal(shouldShowNetworkStep("restricted", "off"), true);
  assert.equal(shouldShowNetworkStep("open", "optional"), true);
  assert.equal(shouldShowNetworkStep("open", "off"), false);
});
