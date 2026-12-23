import { test } from "node:test";
import assert from "node:assert/strict";
import { postLoginView } from "./postLoginView.js";

test("postLoginView: saved deep link → that view", () => {
  assert.deepEqual(
    postLoginView("/agents/my-agent/terminal", null),
    { type: "agent", id: "my-agent", tab: "terminal" }
  );
});

test("postLoginView: saved /login → agents", () => {
  assert.deepEqual(
    postLoginView("/login", null),
    { type: "agents" }
  );
});

test("postLoginView: saved /login?foo=bar → agents", () => {
  assert.deepEqual(
    postLoginView("/login?foo=bar", null),
    { type: "agents" }
  );
});

test("postLoginView: no saved path → agents", () => {
  assert.deepEqual(
    postLoginView(null, null),
    { type: "agents" }
  );
});

test("postLoginView: empty saved path → agents", () => {
  assert.deepEqual(
    postLoginView("", null),
    { type: "agents" }
  );
});

test("postLoginView: saved settings page → settings", () => {
  assert.deepEqual(
    postLoginView("/settings", null),
    { type: "settings", group: "defaults" }
  );
});

test("postLoginView: saved agents page → agents", () => {
  assert.deepEqual(
    postLoginView("/agents", null),
    { type: "agents" }
  );
});

test("postLoginView: ignored parsedView param", () => {
  // parsedView is not used — the decision is based solely on savedPath.
  assert.deepEqual(
    postLoginView(null, { type: "login" }),
    { type: "agents" }
  );
});
