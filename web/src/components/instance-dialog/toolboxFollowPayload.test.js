import test from "node:test";
import assert from "node:assert/strict";
import { shouldSendToolboxFollowChoice, shouldShowToolboxFollowMode, toolboxFollowModeChanged } from "./toolboxFollowPayload.js";

test("only sends a followed catalog choice on create or when the choice changes", () => {
  assert.equal(shouldSendToolboxFollowChoice({ forCreate: true, pinned: false, selectedImageId: "a" }), true);
  assert.equal(shouldSendToolboxFollowChoice({ forCreate: false, pinned: false, selectedImageId: "a", followedImageId: "a" }), false);
  assert.equal(shouldSendToolboxFollowChoice({ forCreate: false, pinned: false, selectedImageId: "b", followedImageId: "a" }), true);
  assert.equal(shouldSendToolboxFollowChoice({ forCreate: false, pinned: true, selectedImageId: "a", followedImageId: "a" }), false);
  assert.equal(shouldSendToolboxFollowChoice({ forCreate: true, pinned: false, selectedImageId: "a", templateMode: true }), false);
});

test("templates do not show follow or pin mode controls", () => {
  assert.equal(shouldShowToolboxFollowMode(false), true);
  assert.equal(shouldShowToolboxFollowMode(true), false);
});

test("follow and pin mode changes are detectable, except in template mode", () => {
  assert.equal(toolboxFollowModeChanged({ templateMode: false, pinned: true, followedImageId: "a" }), true);
  assert.equal(toolboxFollowModeChanged({ templateMode: false, pinned: false, followedImageId: "" }), true);
  assert.equal(toolboxFollowModeChanged({ templateMode: true, pinned: true, followedImageId: "a" }), false);
});
