import { test } from "node:test";
import assert from "node:assert/strict";
import { buildEditDiffRows } from "./editDiff.js";

const catalog = [
  { id: "browser", displayName: "Browser", settings: [{ key: "web", type: "surface", label: "Web UI" }] },
  { id: "terminal", displayName: "Terminal", settings: [] },
  { id: "buildkit", displayName: "Docker build", settings: [{ key: "registryCredentialIds", type: "credentialRefs", label: "Registry credentials" }] },
];

test("buildEditDiffRows: no changes", () => {
  const baseline = { capabilities: { browser: { web: { external: false } }, terminal: {} } };
  const current = { capabilities: { browser: { web: { external: false } }, terminal: {} } };
  assert.deepStrictEqual(buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog }), []);
});

test("buildEditDiffRows: custom env reports names and statuses without values", () => {
  const rows = buildEditDiffRows({
    baseline: { credentials: { customEnv: [{ name: "KEEP", value: "old" }, { name: "REMOVE", value: "secret" }, { name: "CHANGE", value: "old-value" }] } },
    current: { credentials: { customEnv: [{ name: "KEEP", value: "old" }, { name: "CHANGE", value: "new-value" }, { name: "ADD", value: "secret" }] } },
  });
  assert.deepStrictEqual(rows.map(({ label, after, kind }) => ({ label, after, kind })), [
    { label: "Environment variable · REMOVE", after: "Removed", kind: "removed" },
    { label: "Environment variable · CHANGE", after: "Changed", kind: "changed" },
    { label: "Environment variable · ADD", after: "Added", kind: "added" },
  ]);
  assert.ok(!JSON.stringify(rows).includes("secret"));
});

test("buildEditDiffRows: capability added", () => {
  const baseline = { capabilities: { browser: {} } };
  const current = { capabilities: { browser: {}, terminal: {} } };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].kind, "added");
  assert.strictEqual(rows[0].label, "Terminal");
  assert.strictEqual(rows[0].after, "Added");
});

test("buildEditDiffRows: capability removed", () => {
  const baseline = { capabilities: { browser: {}, terminal: {} } };
  const current = { capabilities: { browser: {} } };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].kind, "removed");
  assert.strictEqual(rows[0].label, "Terminal");
  assert.strictEqual(rows[0].after, "Removed");
  assert.strictEqual(rows[0].before, undefined);
});

test("buildEditDiffRows: removed capability has single badge, not Added→Removed", () => {
  const baseline = { capabilities: { browser: { web: { external: true } } } };
  const current = { capabilities: {} };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].kind, "removed");
  assert.strictEqual(rows[0].after, "Removed");
  assert.strictEqual(rows[0].before, undefined);
});

test("buildEditDiffRows: added capability has single badge", () => {
  const baseline = { capabilities: {} };
  const current = { capabilities: { terminal: {} } };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].kind, "added");
  assert.strictEqual(rows[0].after, "Added");
  assert.strictEqual(rows[0].before, undefined);
});

test("buildEditDiffRows: capability setting changed", () => {
  const baseline = { capabilities: { browser: { web: { external: false, host: "old" } } } };
  const current = { capabilities: { browser: { web: { external: true, host: "new" } } } };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 2);
  assert.strictEqual(rows[0].label, "Browser · Web UI · External URL");
  assert.strictEqual(rows[0].before, "Off");
  assert.strictEqual(rows[0].after, "On");
  assert.strictEqual(rows[1].label, "Browser · Web UI · Host");
  assert.strictEqual(rows[1].before, "old");
  assert.strictEqual(rows[1].after, "new");
});

test("buildEditDiffRows: password shows only as changed", () => {
  const baseline = { capabilities: { browser: { web: { external: true } } } };
  const current = { capabilities: { browser: { web: { external: true, password: "secret123" } } } };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].label, "Browser · Web UI · Password");
  assert.strictEqual(rows[0].before, "—");
  assert.strictEqual(rows[0].after, "password changed");
  assert.ok(!JSON.stringify(rows).includes("secret123"));
});

test("buildEditDiffRows: empty password is ignored", () => {
  const baseline = { capabilities: { browser: { web: { external: true } } } };
  const current = { capabilities: { browser: { web: { external: true, password: "" } } } };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 0);
});

test("buildEditDiffRows: non-capability field changed", () => {
  const baseline = { agent: { runtimeClassName: "gvisor", llmBaseUrl: "https://old.example.com" } };
  const current = { agent: { runtimeClassName: "gvisor", llmBaseUrl: "https://new.example.com" } };
  const rows = buildEditDiffRows({ baseline, current, labels: { agent: { runtimeClassName: "Runtime class", llmBaseUrl: "LLM endpoint" } }, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].label, "LLM endpoint");
  assert.strictEqual(rows[0].before, "https://old.example.com");
  assert.strictEqual(rows[0].after, "https://new.example.com");
});

test("buildEditDiffRows: non-capability password changed", () => {
  const baseline = { agent: { serverPassword: "" } };
  const current = { agent: { serverPassword: "newpass" } };
  const rows = buildEditDiffRows({ baseline, current, labels: { agent: { serverPassword: "Server password" } }, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].after, "password changed");
  assert.ok(!JSON.stringify(rows).includes("newpass"));
});

test("buildEditDiffRows: skill added/removed", () => {
  const baseline = { skills: { customSkills: ["a"] } };
  const current = { skills: { customSkills: ["a", "b"] } };
  const rows = buildEditDiffRows({ baseline, current, labels: { skills: { customSkills: "Skills" } }, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].label, "Skills");
  assert.strictEqual(rows[0].before, "a");
  assert.strictEqual(rows[0].after, "a, b");
});

test("buildEditDiffRows: surface turned off", () => {
  const baseline = { capabilities: { browser: { web: { external: true, host: "x" } } } };
  const current = { capabilities: { browser: { web: { external: false, host: "x" } } } };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].label, "Browser · Web UI · External URL");
  assert.strictEqual(rows[0].before, "On");
  assert.strictEqual(rows[0].after, "Off");
});

test("buildEditDiffRows: passwordSet is ignored", () => {
  const baseline = { capabilities: { browser: { web: { external: true, passwordSet: true } } } };
  const current = { capabilities: { browser: { web: { external: true, passwordSet: true } } } };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 0);
});

test("buildEditDiffRows: unknown capability uses id as name", () => {
  const baseline = { capabilities: {} };
  const current = { capabilities: { "custom-caps": {} } };
  const rows = buildEditDiffRows({ baseline, current, labels: {}, capabilityCatalog: catalog });
  assert.strictEqual(rows.length, 1);
  assert.strictEqual(rows[0].label, "custom-caps");
  assert.strictEqual(rows[0].kind, "added");
});

test("buildEditDiffRows: file credential changes show names only", () => {
  const rows = buildEditDiffRows({
    baseline: { credentials: { fileCredentialIds: ["kubeconfig.yaml"] } },
    current: { credentials: { fileCredentialIds: ["deploy-key.pem"] } },
    labels: { credentials: { fileCredentialIds: "Files" } },
  });
  assert.equal(rows.length, 1);
  assert.equal(rows[0].label, "Files");
  assert.equal(rows[0].before, "kubeconfig.yaml");
  assert.equal(rows[0].after, "deploy-key.pem");
  assert.doesNotMatch(JSON.stringify(rows), /content|base64|secret bytes/i);
});


test("buildEditDiffRows: node scheduling fields are included", () => {
  const rows = buildEditDiffRows({
    baseline: { agent: { nodeSelector: { pool: "general" }, tolerations: [] } },
    current: { agent: { nodeSelector: { pool: "agents" }, tolerations: [{ key: "dedicated", operator: "Exists" }] } },
    labels: { agent: { nodeSelector: "Node selector", tolerations: "Tolerations" } },
    capabilityCatalog: catalog,
  });
  assert.deepStrictEqual(rows.map(({ label }) => label), ["Node selector", "Tolerations"]);
});

test("buildEditDiffRows: sandbox permission set selection is listed as a capability change", () => {
  const rows = buildEditDiffRows({
    baseline: { capabilities: { "k8s-sandbox": { permissionSets: ["reader"] } } },
    current: { capabilities: { "k8s-sandbox": { permissionSets: ["reader", "deployments"] } }, agentType: "codex" },
    labels: {},
    capabilityCatalog: [{ id: "k8s-sandbox", displayName: "Kubernetes sandbox", settings: [{ key: "permissionSets", label: "Sandbox permissions" }] }],
  });
  assert.deepEqual(rows, [{ step: "capabilities", stepLabel: "Capabilities", label: "Kubernetes sandbox · Sandbox permissions", before: "reader", after: "reader, deployments", kind: "changed" }]);
});
