import test from "node:test";
import assert from "node:assert/strict";
import { canReviewNetworkDraft, mergeAttachDraft, networkDraftChanged, networkPreviewKey, networkSaveResultText, selectedDiagramLine, lineSelectionKey } from "./networkDraft.js";

test("stable preview keys ignore absent attach and preserve null-peer identity", () => {
  const ingressFrom = [];
  const key = networkPreviewKey({ mode: "open", ingressFrom, agentEgress: "open", attach: {} });
  assert.equal(key, networkPreviewKey({ mode: "open", ingressFrom, agentEgress: "open" }));
});

test("preset refresh retains pending attach changes and drops deleted presets", () => {
  const draft = mergeAttachDraft([{ name: "a", spec: { attach: "optional" } }], { a: "default", removed: "required" }, (p) => p.name);
  assert.deepEqual(draft, { a: "default" });
});

test("draft changes compare every network setting and only current values can match a preview key", () => {
  const network = { mode: "open", ingressFrom: null, agentEgress: "open" };
  const draft = { mode: "open", ingressFrom: [], agentEgress: "open", attach: {} };
  assert.equal(networkDraftChanged(network, draft, [], (p) => p.name), false);
  assert.notEqual(networkPreviewKey(draft), networkPreviewKey({ ...draft, agentEgress: "restricted" }));
  assert.equal(networkDraftChanged(network, { ...draft, agentEgress: "restricted" }, [], (p) => p.name), true);
});

test("same line IDs on ingress and egress have independent selections", () => {
  const incoming = { id: "cluster", reason: "ingress-peers" };
  const outgoing = { id: "cluster", reason: "private-ranges" };
  assert.equal(selectedDiagramLine([incoming, outgoing], lineSelectionKey("in", "cluster"), [incoming]), incoming);
  assert.equal(selectedDiagramLine([incoming, outgoing], lineSelectionKey("out", "cluster"), [incoming]), outgoing);
});

test("review stays disabled for stale, failed, loading, or invalid previews", () => {
  const ready = { changed: true, previewCurrent: true, previewLoading: false, previewError: "", invalid: false };
  assert.equal(canReviewNetworkDraft(ready), true);
  for (const override of [{ previewCurrent: false }, { previewLoading: true }, { previewError: "preview failed" }, { invalid: true }]) {
    assert.equal(canReviewNetworkDraft({ ...ready, ...override }), false);
  }
});

test("partial save keeps a result for every part", () => {
  assert.equal(networkSaveResultText({ network: { status: "saved" }, attach: { status: "failed", error: "conflict" } }), "network: saved. attach: failed — conflict");
});
