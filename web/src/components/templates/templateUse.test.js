import test from "node:test";
import assert from "node:assert/strict";
import { buildSaveAsTemplateBody, buildTemplateDeployBody, groupAndSearchTemplates, templateUseReason } from "./templateUse.js";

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

test("picker groups personal and shared templates and searches metadata", () => {
  const groups = groupAndSearchTemplates([{ name: "One", shared: false }, { name: "Build", description: "Images", shared: true }], "images");
  assert.equal(groups.mine.length, 0);
  assert.equal(groups.shared[0].name, "Build");
});

test("save-as-template body trims values and uses explicit access", () => {
  assert.deepEqual(buildSaveAsTemplateBody({ name: "  Starter ", description: " Desc ", shared: true }), { name: "Starter", description: "Desc", shared: true });
});

test("template deploy body carries open credentials and selected gateway", () => {
  const template = { id: "open", parameters: [{ field: "credentials", needs: [{ id: "model", kind: "env" }, { id: "git", kind: "ssh" }] }, { field: "llmGateway" }] };
  assert.deepEqual(buildTemplateDeployBody(template, " agent ", { credentials: { model: "cred-a", git: "cred-b" }, llmGateway: "Team gateway" }), { name: "agent", templateId: "open", parameters: { credentials: { model: "cred-a", git: "cred-b" }, llmGateway: "Team gateway" } });
});
