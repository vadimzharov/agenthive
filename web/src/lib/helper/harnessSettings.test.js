import test from "node:test";
import assert from "node:assert/strict";
import { buildHarnessHelperValues, helperFleetSettings } from "./harnessSettings.js";
import { buildHelperPlaceValues } from "./context.js";

test("helper fleet settings include only safe switch, choice and size types", () => {
  const schema = [
    { key: "isolation", label: "Isolation", type: "enum" },
    { key: "enabled", label: "Enabled", type: "bool" },
    { key: "resources", label: "Resources", type: "resources" },
    { key: "quota", label: "Quota", type: "quota" },
    { key: "endpoint", type: "string" },
    { key: "secret", type: "credentialRefs" },
    { key: "image", type: "image" },
    { key: "object", type: "object" },
  ];
  const text = helperFleetSettings(schema, {
    isolation: "rootless", enabled: true, resources: { cpu: "2", memory: "1Gi" }, quota: 4,
    endpoint: "GATEWAY_SECRET_MARKER", secret: "CREDENTIAL_SECRET_MARKER", image: "IMAGE_REGISTRY_MARKER", object: "OBJECT_MARKER",
  });
  assert.match(text, /Isolation: rootless/);
  assert.match(text, /Enabled: true/);
  assert.match(text, /Resources: cpu 2, memory 1Gi/);
  assert.match(text, /Quota: 4/);
  for (const forbidden of ["GATEWAY_SECRET_MARKER", "CREDENTIAL_SECRET_MARKER", "IMAGE_REGISTRY_MARKER", "OBJECT_MARKER"]) assert.ok(!text.includes(forbidden));
});

test("Harness helper values use CapabilityInfo and fleet settings API response shapes", () => {
  const capability = {
    id: "buildkit", tier: "core", source: "builtin", displayName: "Buildkit",
    description: "A buildkitd daemon for building and pushing container images.",
    definitionStatus: { message: "definition status marker" }, unavailableReason: "unavailable marker",
  };
  const response = {
    schema: [{ key: "isolation", type: "enum", label: "Isolation" }, { key: "password", type: "credentialRefs" }],
    values: { isolation: "rootless", password: "DO_NOT_SEND" },
    overridden: ["isolation"],
  };
  const values = buildHarnessHelperValues(capability, response, "fleet-settings", 3);
  assert.deepEqual(values, {
    name: "Buildkit", origin: "builtin", tab: "fleet-settings", status: "definition status marker",
    agentCount: 3, settings: "Isolation: rootless",
    description: "A buildkitd daemon for building and pushing container images.",
  });
  assert.ok(!JSON.stringify(values).includes("DO_NOT_SEND"));
});

test("Harness helper values use summary when description is empty", () => {
  const capability = {
    id: "custom-cap", tier: "extension", source: "custom", displayName: "Custom Cap",
    summary: "A custom capability summary",
  };
  const values = buildHarnessHelperValues(capability, null, "overview", 0);
  assert.equal(values.description, "A custom capability summary");
});

test("Harness helper values carry the catalog's capability docs path separately", () => {
  const values = buildHarnessHelperValues({ id: "browser", docs: "/docs/use/capabilities/browser/" }, null, "fleet-settings", 0);
  const safe = buildHelperPlaceValues("harness/capability", values);
  assert.equal(safe.capabilityDocs, "/docs/use/capabilities/browser/");
  const custom = buildHarnessHelperValues({ id: "custom-cap", docs: "https://example.invalid/guide" }, null, "overview", 0);
  assert.equal(buildHelperPlaceValues("harness/capability", custom).capabilityDocs, undefined);
});

test("Harness helper values omit description field when both description and summary are empty", () => {
  const capability = {
    id: "empty-cap", tier: "extension", source: "custom", displayName: "Empty Cap",
  };
  const values = buildHarnessHelperValues(capability, null, "overview", 0);
  assert.ok("description" in values === false);
});

test("Harness helper values prefer description over summary", () => {
  const capability = {
    id: "both-cap", tier: "extension", source: "custom", displayName: "Both Cap",
    description: "The full description",
    summary: "The short summary",
  };
  const values = buildHarnessHelperValues(capability, null, "overview", 0);
  assert.equal(values.description, "The full description");
});
