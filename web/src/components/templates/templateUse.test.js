import test from "node:test";
import assert from "node:assert/strict";
import { buildSaveAsTemplateBody, buildTemplateDeployBody, groupAndSearchTemplates, templateUseReason } from "./templateUse.js";

test("template deploy body includes only declared parameters and applies pinned branches", () => {
  const template = { id: "tpl-1", parameters: [{ field: "repos", required: true, allowed: [{ url: "git@example.com:team/app.git", branch: "main" }] }, { field: "tags" }] };
  assert.deepEqual(buildTemplateDeployBody(template, " app ", { repos: "git@example.com:team/app.git", tags: "one, two", taskInstructions: "ignored" }), {
    name: "app", templateId: "tpl-1", parameters: { repos: [{ url: "git@example.com:team/app.git", ref: "main" }], tags: ["one", "two"] },
  });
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
