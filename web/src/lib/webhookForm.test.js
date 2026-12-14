import { test } from "node:test";
import assert from "node:assert/strict";
import { addWebhookAuthorFilter, shouldRunWebhookPreview, shouldShowWebhookLoading, webhookFormToSpec, webhookToForm } from "./webhookForm.js";
import { WEBHOOK_PRESETS } from "./webhookPresets.js";

test("new webhook forms render before loading saved data", () => {
  assert.equal(shouldShowWebhookLoading(true, true), false);
  assert.equal(shouldShowWebhookLoading(false, true), true);
  assert.equal(shouldShowWebhookLoading(false, false), false);
});

test("preset selection does not preview an incomplete new webhook", () => {
  assert.equal(shouldRunWebhookPreview(true, null), false);
  assert.equal(shouldRunWebhookPreview(true, "github"), true);
  assert.equal(shouldRunWebhookPreview(false, null), true);
});

test("webhook form conversions preserve template parameters and secret-needed state", () => {
  const original = {
    id: "wh-test", name: "template-hook", enabled: true, auth: { type: "token", header: "Authorization" },
    prompt: "Review", maxPerHour: 10, hasSecret: false,
    target: { template: { id: "template-1", parameters: { model: "gpt" }, maxRunning: 2, timeoutSeconds: 600, deleteFinishedAfter: "2h" } },
  };
  const { spec, targetType, secretMode } = webhookToForm(original);
  assert.equal(targetType, "template");
  assert.equal(secretMode, "paste");
  assert.deepEqual(spec.target, original.target);
  assert.deepEqual(webhookFormToSpec(spec, secretMode, ""), { ...spec, generateSecret: false });
  assert.deepEqual(webhookFormToSpec(spec, "paste", "whsec_example").secret, "whsec_example");
});

test("agent form conversions preserve fixed target parameters", () => {
  const original = { name: "agent-hook", enabled: true, auth: {}, prompt: "Review", target: { agent: { id: "agent-1", timeoutSeconds: 900 } } };
  const converted = webhookToForm(original);
  assert.equal(converted.targetType, "agent");
  assert.deepEqual(webhookFormToSpec(converted.spec, "generate", "").target, original.target);
});

test("author-filter shortcut restores the preset row or adds a sender path for custom", () => {
  const current = [{ path: "action", in: ["opened"] }];
  assert.deepEqual(addWebhookAuthorFilter(current, "github", WEBHOOK_PRESETS).at(-1), { ...WEBHOOK_PRESETS.github.filters[3], notIn: [] });
  assert.deepEqual(addWebhookAuthorFilter([], "custom", WEBHOOK_PRESETS)[0], { path: "sender", in: [], notIn: [] });
  assert.equal(current.length, 1);
});
