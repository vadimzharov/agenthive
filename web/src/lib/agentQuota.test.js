import test from "node:test";
import assert from "node:assert/strict";
import { quotaLabel, quotaLimitInput } from "./agentQuota.js";

test("quota labels show usage only for a finite limit", () => {
  assert.equal(quotaLabel({ used: 2, limit: 5 }), "2 / 5 agents");
  assert.equal(quotaLabel({ used: 0, limit: 0 }), "0 / 0 agents: you can't create agents");
  assert.equal(quotaLabel({ used: 2, limit: null }), "");
  assert.equal(quotaLabel(null), "");
});

test("quota limits render blank when unlimited", () => {
  assert.equal(quotaLimitInput(null), "");
  assert.equal(quotaLimitInput(0), "0");
});
