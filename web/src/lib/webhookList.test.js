import { test } from "node:test";
import assert from "node:assert/strict";
import { canManageWebhook, DELIVERY_BADGE, lastDeliveryStatus, visibleDeliveries, webhookEnabledUpdate, webhookSecretRotationRequest } from "./webhookList.js";

test("delivery badges cover the visible statuses", () => {
  for (const status of ["started", "rejected", "failed"]) {
    assert.equal(lastDeliveryStatus({ hasSecret: true, status: { history: [{ result: status }] } }), status);
    assert.ok(DELIVERY_BADGE[status]);
  }
  assert.equal(lastDeliveryStatus({ hasSecret: false, status: { history: [] } }), "needs secret");
  assert.ok(DELIVERY_BADGE["needs secret"]);
});

test("ignored entries are not shown in the delivery list", () => {
  const webhook = { status: { history: [{ result: "started" }, { result: "ignored" }, { result: "failed" }] } };
  assert.deepEqual(visibleDeliveries(webhook.status.history).map((x) => x.result), ["started", "failed"]);
  assert.equal(lastDeliveryStatus({ hasSecret: true, status: { history: [{ result: "ignored" }] } }), null);
});


test("admin enable updates send only webhook spec fields", () => {
  const webhook = { id: "wh-1", owner: "someone", hasSecret: true, status: {}, path: "/hooks/wh-1", warnings: [], name: "hook", enabled: true, auth: { type: "token", header: "X-Token" }, prompt: "Review", target: { agent: { id: "agent-1" } } };
  const payload = webhookEnabledUpdate(webhook, false);
  assert.equal(payload.enabled, false);
  assert.equal(payload.name, "hook");
  assert.equal("id" in payload, false);
  assert.equal("hasSecret" in payload, false);
});

test("only the webhook owner can edit or rotate its secret", () => {
  const owner = { subject: "admin-user", role: "admin" };
  const webhook = { owner: "admin-user" };
  assert.equal(canManageWebhook(owner, webhook), true);
  assert.equal(canManageWebhook({ subject: "another-user", role: "admin" }, webhook), false);
  assert.equal(canManageWebhook({ subject: "another-user", role: "user" }, webhook), false);
});

test("secret rotation sends either generateSecret or the pasted secret", () => {
  assert.deepEqual(webhookSecretRotationRequest(true, "ignored"), { generateSecret: true });
  assert.deepEqual(webhookSecretRotationRequest(false, "paste-me"), { secret: "paste-me" });
});
