import test from "node:test";
import assert from "node:assert/strict";
import { quotaLabel, quotaLimitInput, quotaUsageRows, quotaOwnerSuggestions } from "./agentQuota.js";

test("quota labels show usage only for a finite limit", () => {
  assert.equal(quotaLabel({ used: 2, limit: 5 }), "2 / 5 agents");
  assert.equal(quotaLabel({ used: 0, limit: 0 }), "0 / 0 agents: you can't create agents");
  assert.equal(quotaLabel({ used: 2, limit: null }), "");
  assert.equal(quotaLabel(null), "");
});

test("quota limits render blank when unlimited", () => {
  assert.equal(quotaLimitInput(null), "");
  assert.equal(quotaLimitInput(0), "0");
});

test("quotaUsageRows leaves out none: with 0 agents", () => {
  const owners = [
    { subject: "none:", name: "", agentsUsed: 0, role: "", agentLimit: null },
  ];
  assert.deepEqual(quotaUsageRows(owners), []);
});

test("quotaUsageRows shows none: with agents as unowned", () => {
  const owners = [
    { subject: "none:", name: "", agentsUsed: 3, role: "", agentLimit: 5 },
  ];
  const rows = quotaUsageRows(owners);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].label, "unowned (from auth.mode: none)");
  assert.equal(rows[0].limitDisplay, "\u2014");
  assert.equal(rows[0].agentsUsed, 3);
});

test("quotaUsageRows keeps admin rows unchanged", () => {
  const owners = [
    { subject: "local:admin", name: "Admin", agentsUsed: 2, role: "admin", agentLimit: null },
  ];
  const rows = quotaUsageRows(owners);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].label, "Admin");
  assert.equal(rows[0].limitDisplay, "admin");
});

test("quotaUsageRows keeps unlimited rows unchanged", () => {
  const owners = [
    { subject: "local:alice", name: "Alice", agentsUsed: 1, role: "", agentLimit: null },
  ];
  const rows = quotaUsageRows(owners);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].label, "Alice");
  assert.equal(rows[0].limitDisplay, "unlimited");
});

test("quotaUsageRows keeps limited rows unchanged", () => {
  const owners = [
    { subject: "local:bob", name: "Bob", agentsUsed: 4, role: "", agentLimit: 10 },
  ];
  const rows = quotaUsageRows(owners);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].label, "Bob");
  assert.equal(rows[0].limitDisplay, 10);
});

test("quotaUsageRows handles mixed owners", () => {
  const owners = [
    { subject: "none:", name: "", agentsUsed: 1, role: "", agentLimit: null },
    { subject: "local:admin", name: "Admin", agentsUsed: 2, role: "admin", agentLimit: null },
    { subject: "local:alice", name: "Alice", agentsUsed: 0, role: "", agentLimit: 5 },
  ];
  const rows = quotaUsageRows(owners);
  assert.equal(rows.length, 3);
  assert.equal(rows[0].label, "unowned (from auth.mode: none)");
  assert.equal(rows[0].limitDisplay, "\u2014");
  assert.equal(rows[1].label, "Admin");
  assert.equal(rows[1].limitDisplay, "admin");
  assert.equal(rows[2].label, "Alice");
  assert.equal(rows[2].limitDisplay, 5);
});

test("quotaOwnerSuggestions excludes none:", () => {
  const owners = [
    { subject: "none:", name: "", agentsUsed: 3, role: "", agentLimit: null },
    { subject: "local:alice", name: "Alice", agentsUsed: 1, role: "", agentLimit: null },
    { subject: "local:bob", name: "Bob", agentsUsed: 0, role: "", agentLimit: null },
  ];
  const suggestions = quotaOwnerSuggestions(owners);
  assert.equal(suggestions.length, 2);
  assert.equal(suggestions[0].subject, "local:alice");
  assert.equal(suggestions[1].subject, "local:bob");
});
