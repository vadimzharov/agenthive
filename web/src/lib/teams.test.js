import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { agentHint, agentStatusLabel, candidateOffer, isValidRole, namesText, risksText, teamProblems, teamRiskWarnings } from "./teams.js";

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
    assert.deepEqual(warnings[0].capabilities, ["credentials"]);
  });

  it("handles missing instances", () => {
    const warnings = teamRiskWarnings([{ agentId: "missing" }], []);
    assert.deepEqual(warnings, []);
  });
});

describe("agentHint", () => {
  const agent = { hasChat: true, status: "running", needsUpdate: false, needsRestart: false };
  it("names what is left to do", () => {
    assert.equal(agentHint(agent), "");
    assert.match(agentHint({ ...agent, needsUpdate: true }), /^Update and restart/);
    assert.match(agentHint({ ...agent, needsUpdate: true, needsRestart: true }), /^Update and restart/);
    assert.match(agentHint({ ...agent, needsRestart: true }), /^Restart/);
  });
  it("is empty while the agent starts and without Chat", () => {
    assert.equal(agentHint({ ...agent, needsRestart: true, status: "starting" }), "");
    assert.equal(agentHint({ ...agent, needsUpdate: true, hasChat: false }), "");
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

describe("candidateOffer", () => {
  it("offers free agents, with Chat if they don't have it", () => {
    assert.deepEqual(candidateOffer({ hasChat: true }), { offer: "add" });
    assert.deepEqual(candidateOffer({ hasChat: false }), { offer: "add-chat" });
  });

  it("blocks agents of another team, with or without Chat, and children", () => {
    for (const hasChat of [true, false]) {
      const { offer, reason } = candidateOffer({ hasChat, teamId: "t1", teamName: "website" });
      assert.equal(offer, "blocked");
      assert.match(reason, /^In team website\./);
    }
    assert.deepEqual(candidateOffer({ hasChat: true, reason: "Child agent" }), { offer: "blocked", reason: "Child agent" });
  });
});

describe("namesText", () => {
  it("joins names like a sentence", () => {
    assert.deepEqual([[], ["a"], ["a", "b"], ["a", "b", "c"]].map(namesText), ["", "a", "a and b", "a, b and c"]);
  });
});

describe("risksText", () => {
  it("has one sentence per right", () => {
    const warnings = [{ agentName: "a", capabilities: ["AgentHive access", "credentials"] }, { agentName: "b", capabilities: ["credentials"] }];
    assert.equal(risksText(warnings), "a has AgentHive access. a and b have credentials.");
    assert.equal(risksText([]), "");
  });
});

describe("teamProblems", () => {
  const agent = (id, role, description) => ({ agentId: id, agentName: `agent-${id}`, role, description });
  const teams = [{ id: "t1", name: "Website" }];

  it("accepts a valid team, also under its own name", () => {
    assert.equal(teamProblems({ name: "payments", agents: [agent("1", "architect"), agent("2", " developer ", "Writes code")] }, teams), null);
    assert.equal(teamProblems({ id: "t1", name: "website", agents: [] }, teams), null);
  });

  it("finds problems of the name and the number of agents", () => {
    assert.match(teamProblems({ name: " ", agents: [] }, teams).name, /Enter/);
    assert.match(teamProblems({ name: "x".repeat(64), agents: [] }, teams).name, /63/);
    assert.match(teamProblems({ name: "website", agents: [] }, teams).name, /already/);
    const many = Array.from({ length: 21 }, (_, i) => agent(String(i), `role-${i}`));
    assert.match(teamProblems({ name: "big", agents: many }, teams).agents, /20/);
  });

  it("says what is wrong with each role", () => {
    const { byAgent } = teamProblems({ name: "payments", agents: [
      agent("1", ""), agent("2", "owner"), agent("3", "Lead"), agent("4", "tester"), agent("5", "tester"), agent("6", "agent-1"), agent("7", "writer", "x".repeat(301)),
    ] }, []);
    assert.match(byAgent[1].role, /Enter/);
    assert.match(byAgent[2].role, /owner is you/);
    assert.match(byAgent[3].role, /lowercase/);
    assert.equal(byAgent[4], undefined);
    assert.match(byAgent[5].role, /already the tester/);
    assert.match(byAgent[6].role, /called agent-1/);
    assert.match(byAgent[7].description, /300/);
  });
});
