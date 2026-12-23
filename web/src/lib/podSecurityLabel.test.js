import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { podSecurityLabel } from "../podSecurityLabel.js";

describe("podSecurityLabel", () => {
  it("capitalizes 'restricted'", () => {
    assert.equal(podSecurityLabel("restricted"), "Restricted");
  });

  it("capitalizes 'baseline'", () => {
    assert.equal(podSecurityLabel("baseline"), "Baseline");
  });

  it("capitalizes 'privileged'", () => {
    assert.equal(podSecurityLabel("privileged"), "Privileged");
  });

  it("handles arbitrary level strings", () => {
    assert.equal(podSecurityLabel("unknown"), "Unknown");
  });
});
