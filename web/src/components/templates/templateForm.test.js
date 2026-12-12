import test from "node:test";
import assert from "node:assert/strict";
import { templateInstanceToForm, toolboxForTemplate, withDefaultCapabilities } from "./templateForm.js";

const images = [{ name: "Developer", repository: "tools", tag: "v1", isDefault: true }, { name: "Minimal", repository: "tools-minimal", tag: "v1" }];

test("a template without saved capabilities gets the default set, an empty set stays empty", () => {
  assert.deepEqual(withDefaultCapabilities({ agentType: "opencode" }).capabilities, { toolbox: {}, terminal: {} });
  assert.deepEqual(withDefaultCapabilities({ capabilities: {} }).capabilities, {});
  assert.deepEqual(withDefaultCapabilities({ capabilities: { toolbox: { image: "Minimal" } } }).capabilities, { toolbox: { image: "Minimal" } });
});

test("the toolbox of a template is its named entry, its own image, or the default", () => {
  assert.equal(toolboxForTemplate({ capabilities: { toolbox: { image: "Minimal" } } }, images).name, "Minimal");
  assert.equal(toolboxForTemplate({ capabilities: { toolbox: { image: "Gone" } } }, images), undefined);
  assert.equal(toolboxForTemplate({ toolsImageRepository: "tools-minimal", toolsImageTag: "v1" }, images).name, "Minimal");
  assert.equal(toolboxForTemplate({ toolsImageRepository: "own", toolsImageTag: "v1" }, images), undefined);
  assert.equal(toolboxForTemplate({}, images).name, "Developer");
});

test("a template without an SSH key, runtime class or saved config selects none in the form", () => {
  const form = templateInstanceToForm({ agentType: "opencode" }, {});
  for (const key of ["sshCredentialId", "sshCredentialName", "runtimeClassName", "restoreConfigFrom"]) assert.equal(form[key], "__none__", key);
});
