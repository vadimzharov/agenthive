import test from "node:test";
import assert from "node:assert/strict";
import { credentialNeedsValueBanner, isMissingRestoredCredentialValueError } from "./credentialNeeds.js";

test("credential value banner uses the right singular and plural wording", () => {
  assert.equal(credentialNeedsValueBanner(1), "1 of your credentials needs a value.");
  assert.equal(credentialNeedsValueBanner(3), "3 of your credentials need values.");
});

test("detects a start failure caused by a missing restored credential value", () => {
  assert.equal(isMissingRestoredCredentialValueError("these credentials need a value after a restore from a backup: deploy-key"), true);
  assert.equal(isMissingRestoredCredentialValueError("permission denied"), false);
});
