// Teams page helpers -- data shaping, validation, warning checks.

const ROLE_PATTERN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

const MAX_AGENTS = 20;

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
    if (inst.credentialRefs && inst.credentialRefs.length > 0) {
      risky.push("credentials");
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
// What the owner must do before an agent can talk to its team, "" for nothing.
export function agentHint({ hasChat, status, needsUpdate, needsRestart }) {
  if (!hasChat || status === "starting") return "";
  if (needsUpdate) return "Update and restart this agent, then it can talk to its team.";
  if (needsRestart) return "Restart this agent, then it can talk to its team.";
  return "";
}

export function agentStatusLabel(status) {
  switch (status) {
    case "running": return "Running";
    case "busy": return "Busy";
    case "starting": return "Starting";
    case "stopped": return "Stopped";
    default: return status || "Unknown";
  }
}

// "a, b and c"
export function namesText(names) {
  return names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
}

// One sentence per right: "a and b have credentials."
export function risksText(warnings) {
  const rights = [...new Set(warnings.flatMap((w) => w.capabilities))];
  return rights.map((right) => {
    const names = warnings.filter((w) => w.capabilities.includes(right)).map((w) => w.agentName);
    return `${namesText(names)} ${names.length > 1 ? "have" : "has"} ${right}.`;
  }).join(" ");
}

// What the picker offers for one of the user's agents: "add", "add-chat"
// (saving also adds Chat), or "blocked" with the reason.
export function candidateOffer(candidate) {
  if (candidate.reason) return { offer: "blocked", reason: candidate.reason };
  if (candidate.teamId) return { offer: "blocked", reason: `In team ${candidate.teamName}. An agent can be in one team, so remove it there first.` };
  return { offer: candidate.hasChat ? "add" : "add-chat" };
}

// Problems of a team before it's saved: { name, agents, byAgent: { id: { role, description } } },
// or null. The server checks the same.
export function teamProblems({ id, name, agents }, teams) {
  const problems = { byAgent: {} };
  const trimmed = name.trim();
  if (!trimmed) problems.name = "Enter a name.";
  else if (trimmed.length > 63) problems.name = "Use at most 63 characters.";
  else if (teams.some((t) => t.id !== id && t.name.toLowerCase() === trimmed.toLowerCase())) problems.name = `You already have a team called ${trimmed}.`;
  if (agents.length > MAX_AGENTS) problems.agents = `A team can have at most ${MAX_AGENTS} agents.`;
  const roles = agents.map((a) => a.role.trim());
  agents.forEach((agent, i) => {
    const role = roles[i];
    const mine = {};
    if (!role) mine.role = "Enter a role.";
    else if (role === "owner") mine.role = "owner is you. Choose another role.";
    else if (!isValidRole(role)) mine.role = "Use 1 to 40 lowercase letters, digits and dashes.";
    else if (roles.indexOf(role) !== i) mine.role = `Another agent is already the ${role}.`;
    else if (agents.some((a) => a.agentId !== agent.agentId && a.agentName === role)) mine.role = `Another agent is called ${role}.`;
    if ((agent.description || "").trim().length > 300) mine.description = "Use at most 300 characters.";
    if (mine.role || mine.description) problems.byAgent[agent.agentId] = mine;
  });
  return problems.name || problems.agents || Object.keys(problems.byAgent).length ? problems : null;
}
