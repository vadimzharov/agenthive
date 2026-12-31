import test from "node:test";
import assert from "node:assert/strict";
import { HELPER_PLACES, helperPlaceContext } from "../docsLinks.js";
import { agentPageNetworkHelperValues, buildHelperPlaceValues } from "./context.js";
import { helperQuestionPayload } from "./state.js";

test("every place builder sends only that place's defined fields", () => {
  for (const [placeID, place] of Object.entries(HELPER_PLACES)) {
    const source = Object.fromEntries(place.fields.map(({ key }, index) => [key, `MARKER_${placeID.replaceAll("/", "_")}_${index}`]));
    Object.assign(source, {
      password: "SECRET_PASSWORD_MARKER",
      gatewayURL: "SECRET_GATEWAY_MARKER",
      opencodeConfigJson: "SECRET_CONFIG_MARKER",
      customEnvironmentNames: "CUSTOM_ENV_NAME_MARKER",
      customEnvironmentValues: "CUSTOM_ENV_VALUE_MARKER",
      repositoryURL: "https://user:REPOSITORY_PASSWORD_MARKER@example.invalid/repo",
      bulkEnvironmentText: "BULK_ENVIRONMENT_MARKER",
      taskInstructions: "TASK_INSTRUCTIONS_MARKER",
    });
    const values = buildHelperPlaceValues(placeID, source);
    const fields = helperPlaceContext(placeID, values, {});
    const payload = helperQuestionPayload(placeID, place, "QUESTION_MARKER", fields);
    const expected = place.fields.filter(({ key }) => values[key]).map(({ label }) => label);
    assert.deepEqual(payload.fields.map(({ label }) => label), expected, `${placeID} sent unexpected fields`);
    const text = JSON.stringify(payload);
    for (const marker of ["SECRET_PASSWORD_MARKER", "SECRET_GATEWAY_MARKER", "SECRET_CONFIG_MARKER", "CUSTOM_ENV_NAME_MARKER", "CUSTOM_ENV_VALUE_MARKER", "REPOSITORY_PASSWORD_MARKER", "BULK_ENVIRONMENT_MARKER", "TASK_INSTRUCTIONS_MARKER"]) {
      assert.ok(!text.includes(marker), `${placeID} leaked ${marker}`);
    }
  }
});

test("agent page payload excludes names, repositories, hosts, credentials, environment, task text, and logs", () => {
  const placeID = "agent/page";
  const place = HELPER_PLACES[placeID];
  const source = {
    agentType: "opencode", mode: "persistent", toolsDeliveryMode: "image-volume", state: "running", tab: "network",
    capabilities: ["browser", "agenthive-access"], isChild: false,
    networkMode: "restricted", networkPresets: ["internet-only"],
    editAvailable: true, restoreOnHold: false,
    name: "AGENT_NAME_SECRET_MARKER", repositories: ["REPOSITORY_SECRET_MARKER"],
    host: "internal.example.invalid", url: "https://private.example.invalid/path",
    credentialName: "CREDENTIAL_NAME_SECRET_MARKER", credentialValue: "CREDENTIAL_VALUE_SECRET_MARKER",
    environment: "ENVIRONMENT_SECRET_MARKER", taskInstructions: "TASK_INSTRUCTIONS_SECRET_MARKER",
    logs: "LOG_SECRET_MARKER",
  };
  const values = buildHelperPlaceValues(placeID, source);
  const fields = helperPlaceContext(placeID, values);
  const payload = helperQuestionPayload(placeID, place, "How do I give it internet access?", fields);
  const text = JSON.stringify(payload);
  assert.deepEqual(payload.fields.map(({ label }) => label), place.fields.map(({ label }) => label));
  for (const marker of ["AGENT_NAME_SECRET_MARKER", "REPOSITORY_SECRET_MARKER", "internal.example.invalid", "private.example.invalid", "CREDENTIAL_NAME_SECRET_MARKER", "CREDENTIAL_VALUE_SECRET_MARKER", "ENVIRONMENT_SECRET_MARKER", "TASK_INSTRUCTIONS_SECRET_MARKER", "LOG_SECRET_MARKER"]) {
    assert.ok(!text.includes(marker), `agent page payload sent ${marker}`);
  }
  assert.equal(values.capabilities, '["browser","agenthive-access"]');
  assert.equal(values.networkPresets, '["internet-only"]');
});

test("agent page delivery mode is restricted to supported choices", () => {
  assert.equal(buildHelperPlaceValues("agent/page", { toolsDeliveryMode: "image-volume" }).toolsDeliveryMode, "image-volume");
  assert.equal(buildHelperPlaceValues("agent/page", { toolsDeliveryMode: "unknown" }).toolsDeliveryMode, "");
});

test("agent page network context uses only mode and safe effective preset names", () => {
  const network = agentPageNetworkHelperValues({
    mode: "restricted",
    effectivePresets: [{ name: "internet-only" }, { name: "git-host" }, { name: "https://private.example.invalid" }],
    namespaces: [{ name: "SECRET_NAMESPACE_MARKER" }],
  });
  const values = buildHelperPlaceValues("agent/page", network);
  assert.equal(values.networkMode, "restricted");
  assert.equal(values.networkPresets, '["internet-only","git-host"]');
  const unavailable = buildHelperPlaceValues("agent/page", agentPageNetworkHelperValues(null));
  assert.equal(unavailable.networkMode, "");
  assert.equal(unavailable.networkPresets, "");
});

test("opencode and environment validation messages use fixed text", () => {
  assert.equal(buildHelperPlaceValues("new-agent/agent", { errorKind: "opencode-json", message: "bad SECRET_KEY syntax" }).message, "opencode.json isn't valid JSON");
  assert.equal(buildHelperPlaceValues("credentials/form", { errorKind: "environment-line", message: "API_KEY=SECRET_VALUE" }).message, "An environment line isn't valid");
  assert.equal(buildHelperPlaceValues("credentials/form", { errorKind: "environment-line", message: "" }).message, undefined);
});

test("new page places send counts and safe page context without names or secret values", () => {
  const secretMarkers = [
    "AGENT_NAME_SECRET_MARKER", "TEMPLATE_NAME_SECRET_MARKER", "REPOSITORY_URL_SECRET_MARKER",
    "CONFIG_NAME_SECRET_MARKER", "WEBHOOK_SECRET_MARKER", "API_KEY_SECRET_MARKER",
    "CREDENTIAL_VALUE_SECRET_MARKER", "https://private.example.invalid/path", "secret=PRIVATE_VALUE",
  ];
  const safeValues = {
    "agents/list": { agentCount: 8 },
    "templates/list": { templateCount: 3 },
    "repositories/list": { repositoryCount: 2 },
    "saved-configs/list": { configCount: 4 },
    "webhooks/list": { webhookCount: 5 },
    "api-keys/list": { entryCount: 6 },
    "credentials/list": { entryCount: 7 },
    "images/page": { tab: "Build target", recipeCount: 9, buildCount: 10 },
    "settings/page": { group: "ask-helper" },
    "settings/chat": { group: "chat", chatState: "on", telegramBot: "connected" },
    "teams/list": { teamCount: 2, agentCount: 11 },
    "chat/page": { chatState: "unavailable", telegramBot: "unknown", telegramAccount: "blocked", openQuestions: 2, agentsWithChat: 1, agentCount: 3 },
  };
  for (const [placeID, values] of Object.entries(safeValues)) {
    const source = {
      ...values,
      message: `Request failed: ${secretMarkers.join(" ")}`,
      name: secretMarkers[0], url: secretMarkers[2], keyValue: secretMarkers[5],
      token: secretMarkers[5], password: secretMarkers[8], credentialValue: secretMarkers[6],
    };
    const text = JSON.stringify(buildHelperPlaceValues(placeID, source));
    for (const marker of secretMarkers) assert.ok(!text.includes(marker), `${placeID} sent ${marker}`);
    for (const key of Object.keys(source).filter((key) => key.endsWith("Count") || key === "entryCount")) {
      if (key in values) assert.match(text, new RegExp(`${values[key]}`));
    }
  }
  assert.equal(buildHelperPlaceValues("images/page", { tab: "tab_SECRET_MARKER" }).tab, "");
  assert.equal(buildHelperPlaceValues("settings/page", { group: "group_SECRET_MARKER" }).group, "");
  assert.equal(buildHelperPlaceValues("chat/page", { chatState: "on", telegramBot: "configured", telegramAccount: "linked", openQuestions: 4, agentsWithChat: 2, agentCount: 5, agentName: "PRIVATE_AGENT" }).agentName, undefined);
  assert.equal(buildHelperPlaceValues("chat/page", { openQuestions: "2 agents" }).openQuestions, "");
  assert.equal(buildHelperPlaceValues("settings/chat", { group: "users", chatState: "on" }).group, "");
  assert.equal(buildHelperPlaceValues("agents/list", { agentCount: "agent_SECRET_MARKER" }).agentCount, "");
});

test("template steps use template context and keep credential key names out", () => {
  const templateSteps = ["agent", "repositories", "capabilities", "skills", "credentials", "network", "review", "parameters"];
  for (const step of templateSteps) {
    const placeID = `template/${step}`;
    assert.equal(HELPER_PLACES[placeID].docsPage, "/docs/use/templates/");
    const text = JSON.stringify(buildHelperPlaceValues(placeID, {
      dialog: "Template", agentType: "opencode", mode: "persistent", stepsNeedingFix: "Review",
      message: "Fix the marked step", modelReach: "available", repositoryCount: 2,
      enabledCapabilities: "browser", skillCount: 1, sshKeyAttached: "yes", envEntryCount: 2,
      missingRequiredKeys: "SECRET_ENV_KEY_NAME", reviewSummary: "Agent opencode; 2 repositories",
      token: "TOKEN_SECRET_MARKER", sshPrivateKey: "PRIVATE_KEY_SECRET_MARKER",
      webhookSecret: "WEBHOOK_SECRET_MARKER", repositoryURL: "https://host.example.invalid/repo",
    }));
    for (const marker of ["SECRET_ENV_KEY_NAME", "TOKEN_SECRET_MARKER", "PRIVATE_KEY_SECRET_MARKER", "WEBHOOK_SECRET_MARKER", "host.example.invalid"]) {
      assert.ok(!text.includes(marker), `${placeID} sent ${marker}`);
    }
  }
  assert.equal(HELPER_PLACES["new-agent/from-template"].docsPage, "/docs/use/templates/");
  const fromTemplate = buildHelperPlaceValues("new-agent/from-template", { modelReach: "available", token: "TOKEN_SECRET_MARKER" });
  assert.equal(fromTemplate.modelReach, "available");
  assert.equal(fromTemplate.token, undefined);
});

test("agent page sends an agent type added by an admin, but only an identifier", () => {
  assert.equal(buildHelperPlaceValues("agent/page", { agentType: "team-agent" }).agentType, "team-agent");
  assert.equal(buildHelperPlaceValues("agent/page", { agentType: "see https://host" }).agentType, "");
});
