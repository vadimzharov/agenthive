import test from "node:test";
import assert from "node:assert/strict";
import { attachWithEdits, canReviewNetworkDraft, networkDraftChanged, networkPreviewKey, networkReviewItems, networkSaveResultText } from "./networkDraft.js";

test("stable preview keys ignore absent attach and preserve null-peer identity", () => {
  const ingressFrom = [];
  const key = networkPreviewKey({ mode: "open", ingressFrom, agentEgress: "open", attach: {} });
  assert.equal(key, networkPreviewKey({ mode: "open", ingressFrom, agentEgress: "open" }));
});

test("unsaved Attach changes survive a refresh without hiding saved ones", () => {
  const nameOf = (preset) => preset.name;
  const edits = { a: "default", deleted: "required" };
  assert.deepEqual(attachWithEdits([{ name: "a", spec: { attach: "optional" } }, { name: "b", spec: { attach: "required" } }], edits, nameOf), { a: "default", b: "required" });
});

test("draft changes compare every network setting and only current values can match a preview key", () => {
  const network = { mode: "open", ingressFrom: null, agentEgress: "open" };
  const draft = { mode: "open", ingressFrom: [], agentEgress: "open", attach: {} };
  assert.equal(networkDraftChanged(network, draft, [], (p) => p.name), false);
  assert.notEqual(networkPreviewKey(draft), networkPreviewKey({ ...draft, agentEgress: "restricted" }));
  assert.equal(networkDraftChanged(network, { ...draft, agentEgress: "restricted" }, [], (p) => p.name), true);
});

test("review stays disabled for stale, failed, loading, or invalid previews", () => {
  const ready = { changed: true, previewCurrent: true, previewLoading: false, previewError: "", invalid: false };
  assert.equal(canReviewNetworkDraft(ready), true);
  for (const override of [{ previewCurrent: false }, { previewLoading: true }, { previewError: "preview failed" }, { invalid: true }]) {
    assert.equal(canReviewNetworkDraft({ ...ready, ...override }), false);
  }
});

test("a partial save names only what failed", () => {
  assert.equal(networkSaveResultText({ network: { status: "notAttempted" }, "attach:git": { status: "failed", error: "conflict" }, "attach:web": { status: "saved" } }), "Ingress and egress: not saved. Attach mode of git: conflict");
  assert.equal(networkSaveResultText({ network: { status: "saved" }, "attach:web": { status: "saved" } }), "");
});

test("the review lists each change and nothing else", () => {
  const presets = [{ name: "git", spec: { attach: "optional", displayName: "Company Git" } }, { name: "web", spec: { attach: "default" } }];
  const network = { mode: "open", ingressFrom: null, agentEgress: "open" };
  assert.deepEqual(networkReviewItems({ network, presets, nameOf: (p) => p.name, draft: { mode: "restricted", ingressFrom: [{}], agentEgress: "open", attach: { git: "required", web: "default" } } }),
    ["Ingress: Open → Restricted", "Ingress peers: 0 → 1", "Attach mode of Company Git: Optional → Required"]);
});
