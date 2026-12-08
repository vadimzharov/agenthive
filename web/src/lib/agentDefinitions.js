import { api } from "./api.js";

let catalogPromise;
let catalogCache = [];

export function loadAgentDefinitions() {
  if (!catalogPromise) catalogPromise = api.getAgentDefinitions().then((definitions) => {
    catalogCache = definitions || [];
    return catalogCache;
  }).catch((error) => { catalogPromise = undefined; throw error; });
  return catalogPromise;
}

export function resetAgentDefinitionsForTests() { catalogPromise = undefined; catalogCache = []; }
export function setAgentDefinitionsForTests(definitions) { catalogCache = definitions; }
export function cachedDefinition(agentType) { return definitionFor(catalogCache, agentType); }

export function definitionFor(definitions, agentType) {
  return definitions?.find((definition) => definition.agentType === agentType) || null;
}

export function definitionFields(definition) {
  return {
    id: definition?.agentType || "",
    valid: definition?.valid === true,
    interactiveKind: definition?.interactive?.web ? "web" : definition?.interactive?.terminal ? "terminal" : "none",
    adapter: definition?.adapter || "",
    saveConfig: definition?.saveConfig || { enabled: false, compatibleWith: [] },
    uploadsPath: definition?.paths?.uploads || "agent uploads directory",
    configPath: definition?.paths?.config || "",
    llmKeyEnv: definition?.llm?.keyEnv || "",
    install: definition?.install || {},
    displayName: definition?.displayName || definition?.agentType || "",
  };
}

export function compatibleSavedConfigs(configs, definition) {
  const allowed = new Set([definition?.agentType, ...(definition?.saveConfig?.compatibleWith || [])]);
  return configs.filter((config) => allowed.has(config.agentType));
}
