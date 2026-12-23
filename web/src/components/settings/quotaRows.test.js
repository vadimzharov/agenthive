import test from "node:test";
import assert from "node:assert/strict";
import { quotaRows, setRowLimit, removeOverride, rowsError, quotaPayload, limitState, LIMIT_DEFAULT, LIMIT_NONE, LIMIT_NUMBER } from "./quotaRows.js";

const owners = [
  { subject: "local:alice", name: "alice", role: "admin", agentsUsed: 4 },
  { subject: "local:bob", name: "bob", role: "user", agentsUsed: 8 },
  { subject: "local:carol", name: "carol", role: "user", agentsUsed: 2 },
  { subject: "none:", agentsUsed: 0 },
];

test("three limit states map from overrides", () => {
  assert.deepEqual(limitState({}, "local:bob"), { mode: LIMIT_DEFAULT, value: "" });
  assert.deepEqual(limitState({ "local:bob": null }, "local:bob"), { mode: LIMIT_NONE, value: "" });
  assert.deepEqual(limitState({ "local:bob": 0 }, "local:bob"), { mode: LIMIT_NUMBER, value: "0" });
});

test("rows: owners first, then overrides with no owner row", () => {
  const rows = quotaRows(owners, { "local:bob": 10, "local:dave": 3, "oidc:erin": null });
  assert.deepEqual(rows.map((r) => r.subject), ["local:alice", "local:bob", "local:carol", "local:dave", "oidc:erin"]);
  const dave = rows.find((r) => r.subject === "local:dave");
  assert.equal(dave.orphan, true);
  assert.equal(dave.agentsUsed, 0);
  assert.deepEqual(dave.limit, { mode: LIMIT_NUMBER, value: "3" });
  assert.equal(rows.find((r) => r.subject === "oidc:erin").limit.mode, LIMIT_NONE);
  assert.equal(rows.find((r) => r.subject === "local:carol").limit.mode, LIMIT_DEFAULT);
});

test("admins are read-only and keep a stored override", () => {
  const rows = quotaRows(owners, { "local:alice": 2 });
  const alice = rows.find((r) => r.subject === "local:alice");
  assert.equal(alice.readOnly, true);
  assert.equal(setRowLimit(rows, "local:alice", { mode: LIMIT_NONE, value: "" }).find((r) => r.subject === "local:alice").limit.mode, LIMIT_NUMBER);
  assert.deepEqual(quotaPayload("", rows).overrides, { "local:alice": 2 });
});

test("none: is hidden when it owns nothing, shown read-only otherwise", () => {
  assert.equal(quotaRows(owners, {}).some((r) => r.subject === "none:"), false);
  assert.equal(quotaRows([{ subject: "none:", agentsUsed: 0, credentials: 2 }], {})[0].readOnly, true, "owns credentials only");
  const rows = quotaRows([{ subject: "none:", agentsUsed: 3 }], {});
  assert.equal(rows[0].unowned, true);
  assert.equal(rows[0].readOnly, true);
  assert.equal(rows[0].name, "unowned (from auth.mode: none)");
});

test("add a limit for a listed owner or a new subject", () => {
  let rows = quotaRows(owners, {});
  rows = setRowLimit(rows, "local:carol", { mode: LIMIT_NUMBER, value: "5" });
  rows = setRowLimit(rows, "oidc:frank", { mode: LIMIT_NONE, value: "" });
  assert.equal(rows.filter((r) => r.subject === "local:carol").length, 1);
  assert.equal(rows.at(-1).subject, "oidc:frank");
  assert.equal(rows.at(-1).orphan, true);
  assert.deepEqual(quotaPayload("10", rows), { defaultLimit: 10, overrides: { "local:carol": 5, "oidc:frank": null } });
});

test("remove: override-only rows go, owner rows return to default", () => {
  let rows = quotaRows(owners, { "local:bob": 1, "local:dave": 3 });
  rows = removeOverride(rows, "local:dave");
  rows = removeOverride(rows, "local:bob");
  assert.equal(rows.some((r) => r.subject === "local:dave"), false);
  assert.equal(rows.find((r) => r.subject === "local:bob").limit.mode, LIMIT_DEFAULT);
  assert.deepEqual(quotaPayload("", rows), { defaultLimit: null, overrides: {} });
});

test("validation blocks bad numbers", () => {
  const rows = setRowLimit(quotaRows(owners, {}), "local:bob", { mode: LIMIT_NUMBER, value: "" });
  assert.match(rowsError("", rows), /local:bob/);
  assert.match(rowsError("-1", []), /Default limit/);
  assert.match(rowsError("10001", []), /Default limit/);
  assert.equal(rowsError("0", setRowLimit(rows, "local:bob", { mode: LIMIT_NUMBER, value: "0" })), "");
});
