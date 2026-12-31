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
  externalUrlsSignIn: "/docs/use/external-urls/#sign-in-to-an-external-url",
  securityPSA: "/docs/reference/security/#namespaces-and-pod-security-admission",
  harnessPage: "/docs/admin/harness-page/",
  credentials: "/docs/use/credentials/#credentials",
  savedConfigs: "/docs/use/credentials/#saved-configs",
  settingsPage: "/docs/admin/settings/",
  chatPage: "/docs/use/chat/",
  chatSettings: "/docs/admin/chat/",
  teamsPage: "/docs/use/teams/",
  installPage: "/docs/admin/install/",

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
      { key: "dockerfile", label: "Dockerfile", limit: 7600, trim: "end", canSwitchOff: true, defaultOn: true },
    ],
    suggestedQuestions: ["How do I add a command-line tool?", "What is a base toolbox?", "How do agents get this image?"],
  },
  "images/failed-build": {
    title: "Images, failed build",
    docsPage: "/docs/admin/images/",
    fields: [
      { key: "recipeName", label: "Recipe name", limit: 256, trim: "end" },
      { key: "dockerfile", label: "Dockerfile (current recipe)", limit: 6000, trim: "end", canSwitchOff: true, defaultOn: true },
      { key: "error", label: "Build error", limit: 1800, trim: "start" },
    ],
    suggestedQuestions: ["Why did this build fail?", "How can I fix the error?", "What should I try next?"],
  },
  "new-agent/agent": dialogPlace("New agent, Agent step", "/docs/use/create-agent/#step-1-agent", ["How should I choose these agent settings?", "What should I pick here?", "Why can't I continue?"], [
    field("modelReach", "Model access"), field("agentImageChanged", "Agent image changed"), field("cpuMemory", "CPU and memory"), field("volumeSizes", "Volume sizes"), field("volumeRetention", "Volume retention"), field("runtimeClass", "Runtime class"), field("instructionsFilled", "Task instructions filled"),
  ]),
  "new-agent/repositories": dialogPlace("New agent, Repositories step", "/docs/use/create-agent/#step-2-repositories", ["How do repositories work here?", "What should I pick here?", "Why can't I continue?"], [field("repositoryCount", "Repository count"), field("toolboxEnabled", "Toolbox enabled")]),
  "new-agent/capabilities": dialogPlace("New agent, Capabilities step", "/docs/use/create-agent/#step-3-capabilities", ["What does this capability do?", "What should I pick here?", "Why can't I continue?"], [field("enabledCapabilities", "Capabilities enabled"), field("toolboxImageLabel", "Toolbox image"), field("missingTools", "Missing tools or capabilities")]),
  "new-agent/skills": dialogPlace("New agent, Skills step", "/docs/use/create-agent/#step-4-skills", ["How do skills work?", "What should I pick here?", "Why can't I continue?"], [field("skillCount", "Library skills selected"), field("missingSkills", "Missing skills")]),
  "new-agent/credentials": dialogPlace("New agent, Credentials step", "/docs/use/create-agent/#step-5-credentials", ["How do I attach a credential?", "What should I pick here?", "Why can't I continue?"], [field("sshKeyAttached", "Key attached"), field("envEntryCount", "Variable entry count"), field("fileEntryCount", "File entry count"), field("registryEntryCount", "Registry entry count"), field("missingRequiredKeys", "Required keys missing")]),
  "new-agent/network": dialogPlace("New agent, Network step", "/docs/use/create-agent/#network-step", ["How should I choose network presets?", "What should I pick here?", "Why can't I continue?"], [field("agentPreset", "Agent preset"), field("buildPreset", "Build preset"), field("childPreset", "Child agent preset")]),
  "new-agent/review": dialogPlace("New agent, Review step", "/docs/use/create-agent/#step-6-review", ["Can you review these choices?", "What should I fix?", "Why can't I continue?"], [field("reviewSummary", "Choices made")]),
  "edit-agent/agent": dialogPlace("Edit agent, Agent step", "/docs/use/edit-agent/", ["What can I change here?", "What should I pick here?", "Why can't I continue?"], [field("modelReach", "Model access"), field("agentImageChanged", "Agent image changed"), field("cpuMemory", "CPU and memory"), field("volumeSizes", "Volume sizes"), field("volumeRetention", "Volume retention"), field("runtimeClass", "Runtime class"), field("instructionsFilled", "Task instructions filled")]),
  "edit-agent/repositories": dialogPlace("Edit agent, Repositories step", "/docs/use/edit-agent/", ["How do repository changes work?", "What should I pick here?", "Why can't I continue?"], [field("repositoryCount", "Repository count"), field("toolboxEnabled", "Toolbox enabled")]),
  "edit-agent/capabilities": dialogPlace("Edit agent, Capabilities step", "/docs/use/edit-agent/", ["What does this capability do?", "What should I pick here?", "Why can't I continue?"], [field("enabledCapabilities", "Capabilities enabled"), field("toolboxImageLabel", "Toolbox image"), field("missingTools", "Missing tools or capabilities")]),
  "edit-agent/skills": dialogPlace("Edit agent, Skills step", "/docs/use/edit-agent/", ["How do skills work?", "What should I pick here?", "Why can't I continue?"], [field("skillCount", "Library skills selected"), field("missingSkills", "Missing skills")]),
  "edit-agent/credentials": dialogPlace("Edit agent, Credentials step", "/docs/use/edit-agent/", ["How do I attach a credential?", "What should I pick here?", "Why can't I continue?"], [field("sshKeyAttached", "Key attached"), field("envEntryCount", "Variable entry count"), field("fileEntryCount", "File entry count"), field("registryEntryCount", "Registry entry count"), field("missingRequiredKeys", "Required keys missing")]),
  "edit-agent/network": dialogPlace("Edit agent, Network step", "/docs/use/edit-agent/", ["How should I choose network presets?", "What should I pick here?", "Why can't I continue?"], [field("agentPreset", "Agent preset"), field("buildPreset", "Build preset"), field("childPreset", "Child agent preset")]),
  "edit-agent/review": dialogPlace("Edit agent, Review step", "/docs/use/edit-agent/", ["Can you review these choices?", "What should I fix?", "Why can't I continue?"], [field("reviewSummary", "Choices made")]),
  "template/parameters": dialogPlace("Template, Parameters step", "/docs/use/templates/", ["What does this parameter change?", "Which parameters are required?", "What should I pick here?"], [field("parameterKinds", "Parameter kinds")]),
  "template/agent": dialogPlace("Template, Agent step", "/docs/use/templates/", ["Which agent settings does this template save?", "How do template defaults work?", "What should I set before saving?"], [field("modelReach", "Model access"), field("agentImageChanged", "Agent image changed"), field("cpuMemory", "CPU and memory"), field("volumeSizes", "Volume sizes"), field("volumeRetention", "Volume retention"), field("runtimeClass", "Runtime class"), field("instructionsFilled", "Task instructions filled")]),
  "template/repositories": dialogPlace("Template, Repositories step", "/docs/use/templates/", ["How do repository settings work in a template?", "Can people choose repositories when using this template?", "What should I pick here?"], [field("repositoryCount", "Repository count"), field("toolboxEnabled", "Toolbox enabled")]),
  "template/capabilities": dialogPlace("Template, Capabilities step", "/docs/use/templates/", ["How are capabilities saved in this template?", "What can someone change when using this template?", "What should I pick here?"], [field("enabledCapabilities", "Capabilities enabled"), field("toolboxImageLabel", "Toolbox image"), field("missingTools", "Missing tools or capabilities")]),
  "template/skills": dialogPlace("Template, Skills step", "/docs/use/templates/", ["How are skills saved in a template?", "Can someone choose skills when using it?", "What should I pick here?"], [field("skillCount", "Library skills selected"), field("missingSkills", "Missing skills")]),
  "template/credentials": dialogPlace("Template, Credentials step", "/docs/use/templates/", ["How do credential requirements work in templates?", "Can someone supply their own credentials?", "What should I pick here?"], [field("sshKeyAttached", "Key attached"), field("envEntryCount", "Variable entry count"), field("fileEntryCount", "File entry count"), field("registryEntryCount", "Registry entry count"), field("missingRequiredKeys", "Required keys missing")]),
  "template/network": dialogPlace("Template, Network step", "/docs/use/templates/", ["How are network presets saved in a template?", "Can someone change network settings when using it?", "What should I pick here?"], [field("agentPreset", "Agent preset"), field("buildPreset", "Build preset"), field("childPreset", "Child agent preset")]),
  "template/review": dialogPlace("Template, Review step", "/docs/use/templates/", ["Can you review this template setup?", "What will people be able to change?", "What should I fix before saving?"], [field("reviewSummary", "Choices made")]),
  "new-agent/from-template": dialogPlace("New agent, From template", "/docs/use/templates/", ["How do I create an agent from a template?", "Which settings can I fill in here?", "Why can't I use this template?"], [field("modelReach", "Model access"), field("agentImageChanged", "Agent image changed"), field("cpuMemory", "CPU and memory"), field("volumeSizes", "Volume sizes"), field("volumeRetention", "Volume retention"), field("runtimeClass", "Runtime class"), field("instructionsFilled", "Task instructions filled")]),
  "harness/list": place("Harness", "/docs/admin/harness-page/", ["What is this Harness tab for?", "What should I do here?"], [field("tab", "Open tab")]),
  "harness/capability": place("Harness capability", "/docs/admin/harness-page/#capability-detail", ["What does this capability do?", "How do these settings affect agents?"], [field("name", "Capability name"), field("origin", "Built-in or custom"), field("description", "What it does", 1000), field("tab", "Open tab"), field("status", "Status message"), field("agentCount", "Agents using it"), field("settings", "On/off, choice, and size settings")]),
  "credentials/form": place("Credentials", "/docs/use/credentials/#credentials", ["How do I use this kind of entry?", "What should I do next?"], [field("kind", "Kind"), field("operation", "New or edit"), field("message", "Message on screen")]),
  "network/page": place("Network", "/docs/admin/network/", ["What does this network setting do?", "Why can't I continue?"], [field("ingressMode", "Ingress mode"), field("ingressPeerCount", "Ingress peer count"), field("egressMode", "Egress mode"), field("ciliumFound", "Cilium found"), field("signInOff", "Sign-in off"), field("presets", "Presets and attach modes"), field("message", "Message on screen")]),
  "network/preset-editor": place("Network preset editor", "/docs/admin/network/#writing-rules", ["How should I write this rule?", "What does Attach mode mean?"], [field("presetName", "Preset name"), field("attachMode", "Attach mode"), field("rules", "Rules", 6000, true), field("hostnames", "Host names", 2000, true), field("message", "Message on screen")]),
  "agent/failed": place("Agent that failed to start", "/docs/reference/troubleshooting/", ["Why did this agent fail to start?", "What should I try next?"], [field("agentType", "Agent type"), field("mode", "Mode"), field("toolsDeliveryMode", "Toolbox delivery"), field("phase", "Phase"), field("failedStep", "Failed step"), field("error", "Error", 1800), field("hint", "Hint shown"), field("logs", "Recent log lines", 6000, true, false)]),
  "agent/page": place("Agent page", "/docs/use/agent-page/", ["How do I let this agent create child agents?", "How do I give it internet access?", "How do I add a tool or skill?"], [field("agentType", "Agent type"), field("mode", "Mode"), field("toolsDeliveryMode", "Toolbox delivery"), field("state", "State"), field("tab", "Open tab"), field("capabilities", "Capabilities enabled"), field("isChild", "Child agent"), field("networkMode", "Network mode"), field("networkPresets", "Network presets"), field("editAvailable", "Edit available"), field("restoreOnHold", "On hold after a restore")]),
  "agents/list": place("Agents", "/docs/use/agents/", ["How do I create an agent?", "How can I find an agent that needs attention?", "How do I open an agent's workspace?"], [field("agentCount", "Agent count"), field("message", "Message on screen")]),
  "templates/list": place("Templates", "/docs/use/templates/", ["What is a template?", "How do I create a template?", "What do template parameters do?"], [field("templateCount", "Template count"), field("message", "Message on screen")]),
  "repositories/list": place("Repositories", "/docs/use/create-agent/#step-2-repositories", ["How do I add a repository?", "How do agents use saved repositories?", "What repository URL format is accepted?"], [field("repositoryCount", "Repository count"), field("message", "Message on screen")]),
  "saved-configs/list": place("Saved configs", "/docs/use/credentials/#saved-configs", ["What is included in a saved config?", "How do I restore a saved config?", "How do I edit saved config files?"], [field("configCount", "Saved config count"), field("message", "Message on screen")]),
  "webhooks/list": place("Webhooks", "/docs/use/webhooks/", ["How do I create a webhook?", "How do webhook events start tasks?", "How can I test a webhook?"], [field("webhookCount", "Webhook count"), field("message", "Message on screen")]),
  "api-keys/list": place("API keys", "/docs/use/api-keys/", ["How do I create an API key?", "How do I use an API key with the API?", "How do I revoke an API key?"], [field("entryCount", "Entry count"), field("message", "Message on screen")]),
  "credentials/list": place("Credentials", "/docs/use/credentials/#credentials", ["What kinds of credentials can I save?", "How do I attach a credential to an agent?", "How can I change who can use a credential?"], [field("entryCount", "Entry count"), field("message", "Message on screen")]),
  "images/page": place("Images", "/docs/admin/images/", ["How do I set the build target?", "How do I create a recipe and build an image?", "How do I use an image for agents?"], [field("tab", "Open tab"), field("recipeCount", "Recipe count"), field("buildCount", "Build count"), field("message", "Message on screen")]),
  "settings/page": place("Settings", "/docs/admin/settings/", ["What does this settings group control?", "Which settings can I change here?", "What should I check before saving?"], [field("group", "Settings group"), field("message", "Message on screen")]),
  "chat/page": place("Chat", DOCS.chatPage, ["How do I get my agent to ask me questions?", "How do I answer in Telegram?", "Can I start a conversation with an agent?"], [field("chatState", "Chat state"), field("telegramBot", "Telegram bot"), field("telegramAccount", "Telegram account"), field("openQuestions", "Open question count"), field("agentsWithChat", "Agents with Chat"), field("agentCount", "Agent count"), field("tab", "Open or all questions")]),
  "settings/chat": place("Settings, Chat", DOCS.chatSettings, ["How do I turn Chat on?", "How do I connect the Telegram bot?", "What does each person need to do after the bot is connected?"], [field("group", "Settings group"), field("chatState", "Chat state"), field("telegramBot", "Telegram bot")]),
  "teams/list": place("Teams", DOCS.teamsPage, ["How do I create a team?", "What roles should I use?", "How do agents ask each other?"], [field("teamCount", "Team count"), field("agentCount", "Agent count"), field("message", "Message on screen")]),
};

function field(key, label, limit = 500, canSwitchOff = false, defaultOn = true) { return { key, label, limit, trim: "end", ...(canSwitchOff ? { canSwitchOff: true, defaultOn, ...(key === "logs" ? { warning: "Logs can contain secrets." } : {}) } : {}) }; }
function place(title, docsPage, suggestedQuestions, fields) { return { title, docsPage, fields, suggestedQuestions }; }
function dialogPlace(title, docsPage, suggestedQuestions, fields) { return place(title, docsPage, suggestedQuestions, [field("dialog", "Dialog"), field("agentType", "Agent type"), field("mode", "Mode"), field("stepsNeedingFix", "Steps needing attention"), field("message", "Message on screen"), ...fields]); }

function clipUTF8(value, maxBytes, fromEnd) {
  const chars = Array.from(value);
  const kept = [];
  let bytes = 0;
  const source = fromEnd ? chars.slice().reverse() : chars;
  for (const char of source) {
    const size = new TextEncoder().encode(char).length;
    if (bytes + size > maxBytes) break;
    kept.push(char);
    bytes += size;
  }
  return (fromEnd ? kept.reverse() : kept).join("");
}

export function helperPlaceContext(placeID, values, excludedOptional = {}) {
  const place = HELPER_PLACES[placeID];
  if (!place) throw new Error("Unknown helper place");
  const fields = [];
  let remaining = 8192;
  for (const definition of place.fields) {
    if (definition.canSwitchOff && (typeof excludedOptional === "boolean" ? !excludedOptional : excludedOptional[definition.key] === true)) continue;
    const value = String(values?.[definition.key] ?? "");
    const labelBytes = new TextEncoder().encode(definition.label).length;
    const budget = Math.min(definition.limit, Math.max(0, remaining - labelBytes));
    const clipped = clipUTF8(value, budget, definition.trim === "start");
    const cut = clipped !== value;
    fields.push({ label: definition.label, value: clipped, truncated: cut });
    remaining -= labelBytes + new TextEncoder().encode(clipped).length;
  }
  return fields;
}
