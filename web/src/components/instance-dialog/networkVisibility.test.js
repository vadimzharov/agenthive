import test from "node:test";
import assert from "node:assert/strict";
import { shouldShowNetworkStep } from "./networkVisibility.js";

test("network step remains available for restricted egress", () => {
  assert.equal(shouldShowNetworkStep("restricted", false, "off"), true);
});

test("proxy modes expose the step, but absent API fields preserve old behavior", () => {
  assert.equal(shouldShowNetworkStep("open", true, "optional"), true);
  assert.equal(shouldShowNetworkStep("open", false, "off"), false);
});
