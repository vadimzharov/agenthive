import test from "node:test";
import assert from "node:assert/strict";
import { DEFAULT_EXPIRY_DAYS, MAX_EXPIRY_DAYS, resolveAPIKeyExpiry, validateAPIKeyExpiry } from "./apiKeyExpiry.js";

test("API key expiry settings use built-in fallback values", () => {
  assert.deepEqual(resolveAPIKeyExpiry(), { defaultExpiryDays: 30, maxExpiryDays: 90 });
  assert.equal(DEFAULT_EXPIRY_DAYS, 30);
  assert.equal(MAX_EXPIRY_DAYS, 90);
});

test("API key expiry settings preserve configured default and maximum", () => {
  assert.deepEqual(resolveAPIKeyExpiry({ defaultExpiryDays: 7, maxExpiryDays: 14 }), { defaultExpiryDays: 7, maxExpiryDays: 14 });
  assert.deepEqual(resolveAPIKeyExpiry({ defaultExpiryDays: 30, maxExpiryDays: 180 }), { defaultExpiryDays: 30, maxExpiryDays: 180 });
});

test("API key expiry validation accepts configured maximum and rejects invalid values", () => {
  assert.equal(validateAPIKeyExpiry("180", 180), "");
  assert.equal(validateAPIKeyExpiry("181", 180), "Expiry must be between 1 and 180 days.");
  assert.equal(validateAPIKeyExpiry("1.5", 180), "Expiry must be between 1 and 180 days.");
});
