// Teams page helpers -- data shaping, validation, warning checks.

const ROLE_PATTERN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

// Check that a role string is valid.
export function isValidRole(role) {
  if (!role) return false;
  if (role === "owner") return false;
  if (role.length > 40) return false;
  return ROLE_PATTERN.test(role);
}

// Human-readable labels for risky capabilities.
const RISKY_CAP_LABELS = {
  "k8s-sandbox": "the Kubernetes sandbox",
  "agenthive-access": "AgentHive access",
};

// Check whether any agents in the team have cluster-access capabilities
// or credentials. Returns array of agent names with the risky capability
// labels. Only meaningful when the team has 2+ agents.
export function teamRiskWarnings(teamAgents, instances) {
  if (teamAgents.length < 2) return [];
  const warnings = [];
  for (const agent of teamAgents) {
    const inst = instances.find((i) => i.spec.id === agent.agentId);
    if (!inst) continue;
    const caps = inst.spec.capabilities || {};
    const risky = [];
    for (const [capId, label] of Object.entries(RISKY_CAP_LABELS)) {
      if (caps[capId] != null) risky.push(label);
    }
    // Agents with credentials are also risky: others can use them
    if (inst.spec.credentials && Object.keys(inst.spec.credentials).length > 0) {
      risky.push("credentials attached");
    }
    if (risky.length > 0) {
      warnings.push({
        agentName: inst.spec.name,
        agentId: inst.spec.id,
        capabilities: risky,
      });
    }
  }
  return warnings;
}

// Format a team agent status for display.
export function agentStatusLabel(status) {
  switch (status) {
    case "running": return "Running";
    case "busy": return "Busy";
    case "starting": return "Starting";
    case "stopped": return "Stopped";
    default: return status || "Unknown";
  }
}

// Check if a candidate agent can be added to a team.
// Returns { ok: boolean, reason?: string }
export function candidateStatus(candidate) {
  if (candidate.reason) return { ok: false, reason: candidate.reason };
  if (candidate.teamId) return { ok: false, reason: `In team ${candidate.teamName}. An agent can be in one team, so remove it there first.` };
  if (!candidate.hasChat) return { ok: true, reason: "no-chat" };
  return { ok: true };
}
