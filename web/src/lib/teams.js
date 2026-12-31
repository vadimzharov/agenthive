// Teams page helpers -- data shaping, validation, warning checks.

const ROLE_PATTERN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

// Check that a role string is valid.
export function isValidRole(role) {
  if (!role) return false;
  if (role === "owner") return false;
  if (role.length > 40) return false;
  return ROLE_PATTERN.test(role);
}

// Check whether any agents in the team have cluster-access capabilities
// (Kubernetes sandbox or similar). Returns array of agent names with
// the risky capability labels.
export function teamRiskWarnings(teamAgents, instances) {
  const warnings = [];
  for (const agent of teamAgents) {
    const inst = instances.find((i) => i.spec.id === agent.agentId);
    if (!inst) continue;
    const caps = inst.spec.capabilities || [];
    const risky = caps.filter((c) => {
      // Kubernetes sandbox gives cluster access
      if (c.name === "kubernetes-sandbox") return true;
      // AgentHive access gives cluster access
      if (c.name === "agenthive-access") return true;
      return false;
    });
    if (risky.length > 0) {
      warnings.push({
        agentName: inst.spec.name,
        agentId: inst.spec.id,
        capabilities: risky.map((c) => c.name),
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
