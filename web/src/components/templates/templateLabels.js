export function templateOwnerLabel(template) {
  return template?.builtIn ? "AgentHive" : template?.owner?.split(":").pop() || "—";
}

export function templateAccessLabel(template) {
  return template?.builtIn ? "Everyone" : template?.shared ? "Shared" : "Personal";
}

export function templateParametersLabel(parameters) {
  if (!parameters?.length) return "none: name only";
  const labels = { taskInstructions: "Task instructions", repos: "Repositories", tags: "Tags", credentials: "Credentials", llmGateway: "LLM gateway" };
  return parameters.map((parameter) => `${labels[parameter.field] || parameter.field}${parameter.required ? " *" : ""}`).join(", ");
}
