import test from "node:test";
import assert from "node:assert/strict";
import { canEmbedIDE, ideSurface, shouldMountIDEFrame } from "./ideEmbedding.js";

const instance = (surface) => ({ surfaceUrls: Array.isArray(surface) ? surface : [surface] });

test("IDE can embed only when its frame origin matches the current origin", () => {
  const surface = { capability: "code-server", key: "ide", url: "https://ide.example.test", frameOrigin: "https://app.example.test" };
  assert.equal(canEmbedIDE(instance(surface), "https://app.example.test"), true);
  assert.equal(canEmbedIDE(instance(surface), "https://other.example.test"), false);
});

test("IDE cannot embed without its URL or frame origin", () => {
  assert.equal(canEmbedIDE(instance({ capability: "code-server", key: "ide", frameOrigin: "https://app.example.test" }), "https://app.example.test"), false);
  assert.equal(canEmbedIDE(instance({ capability: "code-server", key: "ide", url: "https://ide.example.test" }), "https://app.example.test"), false);
});

test("ideSurface selects the code-server IDE entry", () => {
  const ide = { capability: "code-server", key: "ide", url: "https://ide.example.test" };
  assert.equal(ideSurface(instance([{ capability: "web-share", key: "share" }, ide])), ide);
});

test("IDE frame remains mounted across tab switches and is removed when unavailable", () => {
  assert.equal(shouldMountIDEFrame("agent-1", "agent-1", true, true, true), true);
  assert.equal(shouldMountIDEFrame("agent-1", "agent-1", true, true, false), false);
  assert.equal(shouldMountIDEFrame("agent-1", "agent-1", false, true, true), false);
  assert.equal(shouldMountIDEFrame("agent-1", "agent-1", true, false, true), false);
  assert.equal(shouldMountIDEFrame("agent-1", "agent-2", true, true, true), false);
});
