import test from "node:test";
import assert from "node:assert/strict";
import { helperPlaceForDialog } from "./helperPlace.js";

test("template editors use a template place for every step", () => {
  for (const step of ["agent", "repos", "caps", "skills", "creds", "network", "parameters", "review"]) {
    assert.match(helperPlaceForDialog({ activeStepID: step, templateMode: {}, editingName: "existing" }), /^template\//);
  }
});

test("New instance from template uses its own helper place", () => {
  assert.equal(helperPlaceForDialog({ activeStepID: "agent", createView: "template", templateMode: null }), "new-agent/from-template");
});

test("ordinary create and edit steps keep their existing places", () => {
  assert.equal(helperPlaceForDialog({ activeStepID: "repos" }), "new-agent/repositories");
  assert.equal(helperPlaceForDialog({ activeStepID: "caps", editingName: "agent-a" }), "edit-agent/capabilities");
});
