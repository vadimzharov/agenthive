import test from "node:test";
import assert from "node:assert/strict";
import { specToForm } from "./specToForm.js";
import { templateInstanceToForm } from "../templates/templateForm.js";

const empty = { repos: [], customEnv: [], nodeSelectorRows: [], tolerations: [], customSkills: [] };

test("spec prefill preserves edit settings and template prefill resets name and hosts", () => {
  const spec = {
    name: "agent", agentType: "opencode", mode: "persistent", capabilities: { buildkit: { registryCredentialIds: ["registry-id"] }, browser: { browser: { external: true } } },
    dockerConfigCredentialIds: ["docker-id"], restoreConfigFromId: "saved-config", llmBaseUrl: "https://llm.example", llmModels: ["one", "two"], llmSetDefault: true,
    envCredentialIds: ["env-id"], fileCredentialIds: ["file-id"], env: [{ name: "CUSTOM", value: "value" }], nodeSelector: { zone: "west" }, opencodeConfigJson: "{}",
    repos: [{ url: "git@example.com:team/repo", ref: "main" }], ingressHost: "agent.example", ingressAuth: "agenthive", cloneIntoSubdir: true,
  };
  const edit = specToForm(spec, empty, "NONE");
  assert.equal(edit.name, "agent");
  assert.equal(edit.ingressHost, "agent.example");
  assert.equal(edit.ingressAuth, "agenthive");
  assert.equal(edit.restoreConfigFrom, "saved-config");
  assert.equal(edit.llmModels, "one\ntwo");
  assert.deepEqual(edit.envCredentialIds, ["env-id"]);
  assert.deepEqual(edit.fileCredentialIds, ["file-id"]);
  assert.deepEqual(edit.customEnv, spec.env);
  assert.deepEqual(edit.nodeSelectorRows, [{ key: "zone", value: "west" }]);
  assert.equal(edit.opencodeConfigJson, "{}");

  const template = templateInstanceToForm(spec, empty);
  assert.equal(template.name, "");
  assert.equal(template.ingressHost, "");
  assert.equal(template.ingressAuth, "agenthive");
  assert.equal(template.restoreConfigFrom, "saved-config");
  assert.equal(template.llmModels, "one\ntwo");
  assert.deepEqual(template.repos.map(({ url, ref }) => ({ url, ref })), [{ url: spec.repos[0].url, ref: "main" }]);
  assert.deepEqual(template.customEnv, spec.env);
  assert.deepEqual(template.nodeSelectorRows, [{ key: "zone", value: "west" }]);
});

test("specToForm leaves an unchosen ingress auth empty", () => {
  assert.equal(specToForm({}, empty).ingressAuth, "");
  assert.equal(templateInstanceToForm({}, empty).ingressAuth, "");
});

test("specToForm: workspaceVolume keeps unset and persistent apart", () => {
  assert.equal(specToForm({ workspaceVolume: "" }, {}).workspaceVolume, "");
  assert.equal(specToForm({ workspaceVolume: "persistent" }, {}).workspaceVolume, "persistent");
  assert.equal(specToForm({}, {}).workspaceVolume, "");
});

test("specToForm: workspaceVolume ephemeral is preserved", () => {
  assert.equal(specToForm({ workspaceVolume: "ephemeral" }, {}).workspaceVolume, "ephemeral");
});

test("specToForm: storageHomeSize and keepHomeFolders are preserved", () => {
  const spec = { storageHomeSize: "15Gi", keepHomeFolders: [".config", ".aws"] };
  const form = specToForm(spec, {});
  assert.equal(form.storageHomeSize, "15Gi");
  assert.deepEqual(form.keepHomeFolders, [".config", ".aws"]);
});

test("specToForm: storageHomeSize and keepHomeFolders default to empty", () => {
  const form = specToForm({}, {});
  assert.equal(form.storageHomeSize, "");
  assert.deepEqual(form.keepHomeFolders, []);
});

test("templateInstanceToForm: storageHomeSize and keepHomeFolders preserved", () => {
  const spec = { storageHomeSize: "20Gi", keepHomeFolders: [".local"] };
  const form = templateInstanceToForm(spec, {});
  assert.equal(form.storageHomeSize, "20Gi");
  assert.deepEqual(form.keepHomeFolders, [".local"]);
});
