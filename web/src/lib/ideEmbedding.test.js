import test from "node:test";
import assert from "node:assert/strict";
import { canEmbedIDE, ideEmbeddingReason, ideSurface, shouldMountIDEFrame, shouldResetOpenedIDE } from "./ideEmbedding.js";

const instance = (surface) => ({ surfaceUrls: Array.isArray(surface) ? surface : [surface] });

test("IDE can embed only when its frame origin matches the current origin", () => {
  const surface = { capability: "code-server", key: "ide", url: "https://ide.example.test", frameOrigin: "https://app.example.test", auth: "agenthive" };
  assert.equal(canEmbedIDE(instance(surface), "https://app.example.test"), true);
  assert.equal(canEmbedIDE(instance(surface), "https://other.example.test"), false);
});

test("IDE cannot embed without its URL or frame origin", () => {
  assert.equal(canEmbedIDE(instance({ capability: "code-server", key: "ide", frameOrigin: "https://app.example.test", auth: "agenthive" }), "https://app.example.test"), false);
  assert.equal(canEmbedIDE(instance({ capability: "code-server", key: "ide", url: "https://ide.example.test", auth: "agenthive" }), "https://app.example.test"), false);
});

test("embedding is denied for Password, unavailable sign-in, and IDE auth issues", () => {
  const surface = { capability: "code-server", key: "ide", url: "https://ide.example.test", frameOrigin: "https://app.example.test", auth: "agenthive" };
  assert.equal(canEmbedIDE(instance({ ...surface, auth: "password" }), "https://app.example.test"), false);
  assert.equal(canEmbedIDE(instance(surface), "https://app.example.test", "none"), false);
  assert.equal(canEmbedIDE({ ...instance(surface), surfaceAuthIssues: [{ capability: "code-server", key: "ide", reason: "blocked" }] }, "https://app.example.test"), false);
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

test("opened IDE state resets when embedding becomes impossible", () => {
  assert.equal(shouldResetOpenedIDE("agent-1", "agent-1", false), true);
  assert.equal(shouldResetOpenedIDE("agent-1", "agent-1", true), false);
  assert.equal(shouldResetOpenedIDE("agent-1", "agent-2", false), false);
});

test("IDE fallback explains each setup and address case", () => {
  assert.match(ideEmbeddingReason(instance(null), "https://app.example.test"), /Set an external URL/);
  const base = { capability: "code-server", key: "ide", url: "https://ide.example.test", auth: "agenthive" };
  assert.match(ideEmbeddingReason(instance({ ...base, auth: "password" })), /Switch the IDE to AgentHive sign-in/);
  assert.equal(ideEmbeddingReason({ ...instance(base), surfaceAuthIssues: [{ capability: "code-server", key: "ide", reason: "sign-in host conflict" }] }), "sign-in host conflict");
  assert.match(ideEmbeddingReason(instance(base), "https://app.example.test", "none"), /not available on this install/);
  assert.match(ideEmbeddingReason(instance({ ...base, frameOrigin: "https://main.example.test" }), "https://alternate.example.test"), /main URL/);
  assert.match(ideEmbeddingReason(instance(base)), /Open it in a new tab/);
  assert.equal(ideEmbeddingReason(instance({ ...base, frameOrigin: "https://app.example.test" }), "https://app.example.test", "local", "temporary check failure"), "Could not verify the AgentHive session: temporary check failure");
});
