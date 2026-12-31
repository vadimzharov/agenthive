import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { isValidRole, teamRiskWarnings, agentStatusLabel, candidateStatus } from "./teams.js";

describe("isValidRole", () => {
  it("accepts valid roles", () => {
    assert.equal(isValidRole("architect"), true);
    assert.equal(isValidRole("code-reviewer"), true);
    assert.equal(isValidRole("a1"), true);
  });

  it("accepts single-character roles", () => {
    assert.equal(isValidRole("a"), true);
    assert.equal(isValidRole("z"), true);
    assert.equal(isValidRole("1"), true);
  });

  it("rejects invalid roles", () => {
    assert.equal(isValidRole(""), false);
    assert.equal(isValidRole("owner"), false);
    assert.equal(isValidRole("Architect"), false);
    assert.equal(isValidRole("code_reviewer"), false);
    assert.equal(isValidRole("-start"), false);
    assert.equal(isValidRole("end-"), false);
  });

  it("rejects roles over 40 characters", () => {
    assert.equal(isValidRole("a".repeat(41)), false);
    assert.equal(isValidRole("a".repeat(40)), true);
  });
});

describe("teamRiskWarnings", () => {
  it("returns warnings for agents with risky capabilities (map shape)", () => {
    const instances = [
      { spec: { id: "1", name: "coder", capabilities: { "k8s-sandbox": {} } } },
      { spec: { id: "2", name: "reviewer", capabilities: { terminal: {} } } },
      { spec: { id: "3", name: "admin", capabilities: { "agenthive-access": {} } } },
    ];
    const teamAgents = [
      { agentId: "1" }, { agentId: "2" }, { agentId: "3" },
    ];
    const warnings = teamRiskWarnings(teamAgents, instances);
    assert.equal(warnings.length, 2);
    assert.equal(warnings[0].agentName, "coder");
    assert.deepEqual(warnings[0].capabilities, ["the Kubernetes sandbox"]);
    assert.equal(warnings[1].agentName, "admin");
    assert.deepEqual(warnings[1].capabilities, ["AgentHive access"]);
  });

  it("returns no warnings for safe agents", () => {
    const instances = [
      { spec: { id: "1", name: "coder", capabilities: { terminal: {}, browser: {} } } },
    ];
    const teamAgents = [{ agentId: "1" }];
    assert.deepEqual(teamRiskWarnings(teamAgents, instances), []);
  });

  it("returns no warnings when team has fewer than 2 agents", () => {
    const instances = [
      { spec: { id: "1", name: "coder", capabilities: { "k8s-sandbox": {} } } },
    ];
    const teamAgents = [{ agentId: "1" }];
    assert.deepEqual(teamRiskWarnings(teamAgents, instances), []);
  });

  it("includes agents with credentials", () => {
    const instances = [
      { spec: { id: "1", name: "coder", capabilities: {} }, credentialRefs: [{ id: "ssh-1", name: "deploy-key", kind: "ssh" }] },
      { spec: { id: "2", name: "reviewer", capabilities: {} } },
    ];
    const teamAgents = [{ agentId: "1" }, { agentId: "2" }];
    const warnings = teamRiskWarnings(teamAgents, instances);
    assert.equal(warnings.length, 1);
    assert.deepEqual(warnings[0].capabilities, ["credentials attached"]);
  });

  it("handles missing instances", () => {
    const warnings = teamRiskWarnings([{ agentId: "missing" }], []);
    assert.deepEqual(warnings, []);
  });
});

describe("agentStatusLabel", () => {
  it("formats known statuses", () => {
    assert.equal(agentStatusLabel("running"), "Running");
    assert.equal(agentStatusLabel("busy"), "Busy");
    assert.equal(agentStatusLabel("starting"), "Starting");
    assert.equal(agentStatusLabel("stopped"), "Stopped");
  });

  it("handles unknown statuses", () => {
    assert.equal(agentStatusLabel(""), "Unknown");
    assert.equal(agentStatusLabel(null), "Unknown");
    assert.equal(agentStatusLabel("weird"), "weird");
  });
});

describe("candidateStatus", () => {
  it("allows chat agents not in a team", () => {
    const c = { hasChat: true };
    const s = candidateStatus(c);
    assert.equal(s.ok, true);
    assert.equal(s.reason, undefined);
  });

  it("allows agents without chat (with hint)", () => {
    const c = { hasChat: false };
    const s = candidateStatus(c);
    assert.equal(s.ok, true);
    assert.equal(s.reason, "no-chat");
  });

  it("blocks agents in another team", () => {
    const c = { hasChat: true, teamId: "t1", teamName: "website" };
    const s = candidateStatus(c);
    assert.equal(s.ok, false);
    assert.ok(s.reason?.includes("In team website"));
  });

  it("blocks agents in another team even without chat (teamId before hasChat)", () => {
    const c = { hasChat: false, teamId: "t1", teamName: "website" };
    const s = candidateStatus(c);
    assert.equal(s.ok, false);
    assert.ok(s.reason?.includes("In team website"));
  });

  it("blocks agents with a reason", () => {
    const c = { hasChat: true, reason: "Child agent" };
    const s = candidateStatus(c);
    assert.equal(s.ok, false);
    assert.equal(s.reason, "Child agent");
  });
});
