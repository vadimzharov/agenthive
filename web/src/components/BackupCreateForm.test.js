import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { backupCanCreate } from "../lib/backupForm.js";

describe("backupCanCreate", () => {
  it("returns false when plan is null", () => {
    assert.equal(backupCanCreate(null, "sig", "sig", false, false), false);
  });

  it("returns false when signature is stale", () => {
    const plan = { nameAvailable: true, unresolved: false };
    assert.equal(backupCanCreate(plan, "old", "new", false, false), false);
  });

  it("returns false when still previewing", () => {
    const plan = { nameAvailable: true, unresolved: false };
    assert.equal(backupCanCreate(plan, "sig", "sig", true, false), false);
  });

  it("returns false when name is not available", () => {
    const plan = { nameAvailable: false, unresolved: false };
    assert.equal(backupCanCreate(plan, "sig", "sig", false, false), false);
  });

  it("returns false when there are unresolved credentials", () => {
    const plan = { nameAvailable: true, unresolved: true };
    assert.equal(backupCanCreate(plan, "sig", "sig", false, false), false);
  });

  it("returns false when name is a duplicate", () => {
    const plan = { nameAvailable: true, unresolved: false };
    assert.equal(backupCanCreate(plan, "sig", "sig", false, true), false);
  });

  it("returns true when all conditions are met", () => {
    const plan = { nameAvailable: true, unresolved: false };
    assert.equal(backupCanCreate(plan, "sig", "sig", false, false), true);
  });
});
