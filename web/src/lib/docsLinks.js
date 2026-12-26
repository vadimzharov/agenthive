// Centralized documentation URLs used by the UI.
// Every docs link in the app should reference a DOCS key.

export const DOCS = {
  index: "/docs/",
  apiReference: "/docs/api/reference/",
  createEditAgent: "/docs/use/create-agent/",
  createEditAgentMode: "/docs/use/create-agent/#mode",
  createEditAgentLlm: "/docs/reference/agent-options/#llm-gateway",
  createEditAgentImage: "/docs/reference/agent-options/#agent-image",
  createEditAgentToolbox: "/docs/use/capabilities/toolbox/",
  createEditAgentStorage: "/docs/reference/agent-options/#storage",
  createEditAgentRetention: "/docs/reference/agent-options/#volume-retention",
  createEditAgentRuntime: "/docs/reference/agent-options/#runtime-class",
  createEditAgentRepos: "/docs/reference/agent-options/#repositories",
  createEditAgentCaps: "/docs/use/capabilities/",
  createEditAgentSkills: "/docs/reference/agent-options/#skills",
  createEditAgentCredentials: "/docs/reference/agent-options/#credentials",
  createEditAgentBuildSandbox: "/docs/use/capabilities/docker-build/",
  createEditAgentTerminal: "/docs/use/capabilities/terminal/",
  createEditAgentBrowser: "/docs/use/capabilities/browser/",
  createEditAgentOcjson: "/docs/reference/agent-options/#opencode-json",
  externalUrls: "/docs/use/external-urls/",
  securityPSA: "/docs/reference/security/#namespaces-and-pod-security-admission",
  harnessPage: "/docs/admin/harness-page/",
  credentials: "/docs/use/credentials/#credentials",
  savedConfigs: "/docs/use/credentials/#saved-configs",
  settingsPage: "/docs/admin/settings/",
  imagesPage: "/docs/admin/images/",
  tasksOnPersistentAgents: "/docs/use/tasks/#tasks-on-persistent-agents",
  webhooks: "/docs/use/webhooks/",
};

// Ask helper context is an explicit allowlist. Never serialize a whole page
// object here: only these named values are copied into a question.
export const HELPER_PLACES = {
  "images/recipe-editor": {
    title: "Images, recipe editor",
    docsPage: DOCS.imagesPage || "/docs/admin/images/",
    fields: [
      { key: "recipeName", label: "Recipe name", limit: 256, trim: "end" },
      { key: "dockerfile", label: "Dockerfile", limit: 7600, trim: "end" },
    ],
    suggestedQuestions: ["How do I add a command-line tool?", "What is a base toolbox?", "How do agents get this image?"],
  },
  "images/failed-build": {
    title: "Images, failed build",
    docsPage: "/docs/admin/images/",
    fields: [
      { key: "recipeName", label: "Recipe name", limit: 256, trim: "end" },
      { key: "dockerfile", label: "Dockerfile", limit: 6000, trim: "end" },
      { key: "error", label: "Build error", limit: 1800, trim: "start" },
    ],
    suggestedQuestions: ["Why did this build fail?", "How can I fix the error?", "What should I try next?"],
  },
};

export function helperPlaceContext(placeID, values, includeDockerfile = true) {
  const place = HELPER_PLACES[placeID];
  if (!place) throw new Error("Unknown helper place");
  const fields = [];
  let remaining = 8192;
  for (const definition of place.fields) {
    if (definition.key === "dockerfile" && !includeDockerfile) continue;
    const value = String(values?.[definition.key] ?? "");
    const budget = Math.min(definition.limit, Math.max(0, remaining - definition.label.length));
    const chars = Array.from(value);
    const cut = chars.length > budget;
    const kept = cut ? (definition.trim === "start" ? chars.slice(-budget) : chars.slice(0, budget)) : chars;
    fields.push({ label: definition.label, value: kept.join(""), truncated: cut });
    remaining -= definition.label.length + kept.join("").length;
  }
  return fields;
}
