import test from "node:test";
import assert from "node:assert/strict";
import { buildSaveAsTemplateBody, buildTemplateDeployBody, gatewayToPreselect, groupAndSearchTemplates, initialTemplateParameters, missingRequiredTemplateCredentials, templateUseReason } from "./templateUse.js";

test("template deploy body includes only declared parameters and applies pinned branches", () => {
  const template = { id: "tpl-1", parameters: [{ field: "repos", required: true, allowed: [{ url: "git@example.com:team/app.git", branch: "main" }] }, { field: "tags" }] };
  assert.deepEqual(buildTemplateDeployBody(template, " app ", { repos: "git@example.com:team/app.git", tags: "one, two", taskInstructions: "ignored" }), {
    name: "app", templateId: "tpl-1", parameters: { repos: [{ url: "git@example.com:team/app.git", ref: "main" }], tags: ["one", "two"] },
  });
});

test("template repository fill preserves fixed branch and free SSH URL refs", () => {
  const pinned = { id: "pinned", parameters: [{ field: "repos", allowed: [{ url: "git@example.com:team/app.git", branch: "main" }] }] };
  assert.deepEqual(buildTemplateDeployBody(pinned, "agent", { repos: { url: "git@example.com:team/app.git" } }).parameters.repos, [{ url: "git@example.com:team/app.git", ref: "main" }]);
  const free = { id: "free", parameters: [{ field: "repos" }] };
  assert.deepEqual(buildTemplateDeployBody(free, "agent", { repos: { url: "git@example.com:team/app.git", ref: "topic" } }).parameters.repos, [{ url: "git@example.com:team/app.git", ref: "topic" }]);
});

test("template use is denied for capabilities gated in fleet settings", () => {
  const template = { instance: { capabilities: { buildkit: {} } } };
  assert.match(templateUseReason(template, { user: { role: "user" }, gatingSettings: { allowBuildkit: false } }), /BuildKit/);
  assert.equal(templateUseReason(template, { user: { role: "admin" } }), "");
});

test("picker groups built-in, personal and shared templates and excludes hidden entries", () => {
  const groups = groupAndSearchTemplates([{ name: "Starter", builtIn: true }, { name: "Hidden", builtIn: true, hidden: true }, { name: "One", shared: false }, { name: "Build", description: "Images", shared: true }], "images");
  assert.equal(groups.builtIn.length, 0);
  assert.equal(groups.mine.length, 0);
  assert.equal(groups.shared[0].name, "Build");
  const all = groupAndSearchTemplates([{ name: "Starter", builtIn: true }, { name: "Hidden", builtIn: true, hidden: true }]);
  assert.equal(all.builtIn.length, 1);
  assert.equal(all.builtIn[0].name, "Starter");
});

test("template fill starts with the template's open task instructions", () => {
  assert.deepEqual(initialTemplateParameters({ instance: { taskInstructions: "read-only first" }, parameters: [{ field: "taskInstructions", required: true }] }), { taskInstructions: "read-only first" });
  assert.deepEqual(initialTemplateParameters({ instance: { taskInstructions: "fixed" }, parameters: [] }), {});
});

test("save-as-template body trims values and uses explicit access", () => {
  assert.deepEqual(buildSaveAsTemplateBody({ name: "  Starter ", description: " Desc ", shared: true }), { name: "Starter", description: "Desc", shared: true });
});

test("template deploy body carries open credentials and selected gateway", () => {
  const template = { id: "open", parameters: [{ field: "credentials", needs: [{ id: "model", kind: "env" }, { id: "git", kind: "ssh" }] }, { field: "llmGateway" }] };
  assert.deepEqual(buildTemplateDeployBody(template, " agent ", { credentials: { model: "cred-a", git: "cred-b" }, llmGateway: "Team gateway" }), { name: "agent", templateId: "open", parameters: { credentials: { model: "cred-a", git: "cred-b" }, llmGateway: "Team gateway" } });
});

test("required credentials are reported when missing or mismatched", () => {
  const need = { id: "cluster", label: "Kubeconfig", kind: "file", envVar: "KUBECONFIG", required: true };
  const template = { parameters: [{ field: "credentials", needs: [need] }] };
  assert.deepEqual(missingRequiredTemplateCredentials(template, {}, []), [need]);
  assert.deepEqual(missingRequiredTemplateCredentials(template, { credentials: { cluster: "wrong" } }, [{ id: "wrong", kind: "file", envVar: "OTHER" }]), [need]);
  assert.deepEqual(missingRequiredTemplateCredentials(template, { credentials: { cluster: "ok" } }, [{ id: "ok", kind: "file", envVar: "KUBECONFIG" }]), []);
});

test("single gateway preselection happens once per template, including after clearing", () => {
  const seen = new Set();
  const gateways = [{ name: "Team" }];
  assert.equal(gatewayToPreselect({ id: "template-a", instance: { agentType: "opencode" } }, gateways, "", seen), "Team");
  assert.equal(gatewayToPreselect({ id: "template-a", instance: { agentType: "opencode" } }, gateways, "", seen), "");
  assert.equal(gatewayToPreselect({ id: "template-b", instance: { agentType: "opencode" } }, gateways, "", seen), "Team");
  assert.equal(gatewayToPreselect({ id: "template-c", instance: { agentType: "claude" } }, gateways, "", seen), "");
  assert.equal(gatewayToPreselect({ id: "template-d", instance: { agentType: "opencode", llmBaseUrl: "https://llm.example.com/v1" } }, gateways, "", seen), "");
});

test("built-in template use reports missing toolbox and sign-in requirements", () => {
  const template = { builtIn: true, instance: { capabilities: { toolbox: { image: "Minimal" }, "agenthive-access": {} } } };
  assert.match(templateUseReason(template, { user: { role: "user", mode: "none" }, toolboxImages: [] }), /Minimal.*unavailable/);
  assert.match(templateUseReason(template, { user: { role: "user", mode: "none" }, toolboxImages: [{ name: "Minimal" }] }), /sign-in/);
  assert.equal(templateUseReason(template, { user: { role: "user", mode: "local" }, toolboxImages: [{ name: "Minimal" }] }), "");
});
