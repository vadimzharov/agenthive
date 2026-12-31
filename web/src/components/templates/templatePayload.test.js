import test from "node:test";
import assert from "node:assert/strict";
import { buildTemplatePayload, templateInstanceWithToolboxName, templateParametersFromModes } from "./templatePayload.js";
import { templateInstanceToForm } from "./templateForm.js";

test("all parameter modes map to required and optional definitions", () => {
  const fields = ["taskInstructions", "repos", "tags"];
  for (const a of ["fixed", "optional", "required"]) for (const b of ["fixed", "optional", "required"]) for (const c of ["fixed", "optional", "required"]) {
    const modes = Object.fromEntries(fields.map((field, i) => [field, { mode: [a, b, c][i] }]));
    const expected = fields.flatMap((field, i) => [a, b, c][i] === "fixed" ? [] : [{ field, required: [a, b, c][i] === "required" }]);
    assert.deepEqual(templateParametersFromModes(modes), expected);
  }
});

test("repository parameters support allowed branches and any SSH URL", () => {
  assert.deepEqual(templateParametersFromModes({ repos: { mode: "required", allowedMode: "list" } }, [{ url: "git@example.com:a/b.git" }, { url: "git@example.com:c/d.git", ref: "release" }]), [{ field: "repos", required: true, allowed: [{ url: "git@example.com:a/b.git" }, { url: "git@example.com:c/d.git", branch: "release" }] }]);
  assert.deepEqual(templateParametersFromModes({ repos: { mode: "optional", allowedMode: "any" } }, [{ url: "ignored" }]), [{ field: "repos", required: false }]);
  assert.deepEqual(templateParametersFromModes({ repos: { mode: "required", allowed: [{ url: " git@example.com:a/b.git ", branch: " main " }, { url: "git@example.com:c/d.git", branch: "" }] } }), [
    { field: "repos", required: true, allowed: [{ url: "git@example.com:a/b.git", branch: "main" }, { url: "git@example.com:c/d.git" }] },
  ]);
  assert.deepEqual(templateParametersFromModes({ repos: { mode: "optional", allowedMode: "any" } }), [{ field: "repos", required: false }]);
});

test("template payload strips agent names, hosts, passwords, and credential names", () => {
  const payload = buildTemplatePayload({ name: " Example ", instance: { name: "agent", serverPassword: "secret", ingressHost: "host", sshCredentialName: "key", envCredentialNames: ["x"], capabilities: { browser: { browser: { host: "host", password: "secret" } } } } });
  assert.equal(payload.name, "Example");
  assert.deepEqual(payload.instance, { capabilities: { browser: { browser: {} } } });
});

test("toolbox images keep unknown custom images and do not pin the catalog default", () => {
  const custom = { toolsImageRepository: "custom/tools", toolsImageTag: "old", capabilities: { toolbox: { delivery: "copy" } } };
  assert.deepEqual(templateInstanceWithToolboxName(custom, null), custom);
  assert.deepEqual(templateInstanceWithToolboxName(custom, { name: "Minimal", isDefault: true }), { capabilities: { toolbox: { delivery: "copy" } } });
  assert.deepEqual(templateInstanceWithToolboxName(custom, { name: "Kubernetes", isDefault: false }), { capabilities: { toolbox: { delivery: "copy", image: "Kubernetes" } } });
});

test("template payload omits custom pod labels when labels are empty or entered", () => {
  for (const labels of [{}, { team: "payments" }]) {
    const payload = buildTemplatePayload({ name: "Setup", instance: { agentType: "claude", labels } });
    assert.equal(Object.hasOwn(payload.instance, "labels"), false);
  }
});

test("template payload preserves nested capability fields named labels", () => {
  const payload = buildTemplatePayload({
    name: "Setup",
    instance: { labels: { team: "payments" }, capabilities: { "my-cap": { labels: { display: "compact" } } } },
  });
  assert.equal(Object.hasOwn(payload.instance, "labels"), false);
  assert.deepEqual(payload.instance.capabilities["my-cap"].labels, { display: "compact" });
});

test("template form mapper round-trips all supported ordinary form fields", () => {
  const form = {
    agentType: "claude", mode: "task", tags: ["team"], taskInstructions: "Do work", repos: [{ key: "r", url: "git@example.com:a/b", ref: "main" }], cloneIntoSubdir: true,
    imageRepository: "agent", imageTag: "v1", toolsImageRepository: "tools", toolsImageTag: "v2", storageConfigSize: "1Gi", storageDataSize: "2Gi", storageWorkspaceSize: "3Gi",
    resourceRequestsCpu: "1", resourceRequestsMemory: "2Gi", resourceLimitsMemory: "3Gi", volumeRetentionPolicy: "retain", opencodeConfigJson: "{}", llmBaseUrl: "https://example.com", llmModels: "one\ntwo", llmSetDefault: true,
    sshCredentialId: "ssh-id", envCredentialIds: ["env-id"], fileCredentialIds: ["file-id"], customEnv: [{ name: "A", value: "B" }], nodeSelectorRows: [{ key: "zone", value: "west" }], tolerations: [], customSkills: ["skill"], deletionProtection: true, readOnlyRootFilesystem: true,
  };
  const instance = {
    agentType: form.agentType, mode: form.mode, tags: form.tags, taskInstructions: form.taskInstructions, repos: [{ url: form.repos[0].url, ref: form.repos[0].ref }], cloneIntoSubdir: form.cloneIntoSubdir,
    imageRepository: form.imageRepository, imageTag: form.imageTag, toolsImageRepository: form.toolsImageRepository, toolsImageTag: form.toolsImageTag,
    storageConfigSize: form.storageConfigSize, storageDataSize: form.storageDataSize, storageWorkspaceSize: form.storageWorkspaceSize, resourceRequestsCpu: form.resourceRequestsCpu,
    resourceRequestsMemory: form.resourceRequestsMemory, resourceLimitsMemory: form.resourceLimitsMemory, volumeRetentionPolicy: form.volumeRetentionPolicy, opencodeConfigJson: form.opencodeConfigJson,
    llmBaseUrl: form.llmBaseUrl, llmModels: form.llmModels.split("\n"), llmSetDefault: form.llmSetDefault, sshCredentialId: form.sshCredentialId, envCredentialIds: form.envCredentialIds,
    fileCredentialIds: form.fileCredentialIds, env: form.customEnv, nodeSelector: { zone: "west" }, customSkills: form.customSkills, deletionProtection: form.deletionProtection, readOnlyRootFilesystem: form.readOnlyRootFilesystem,
  };
  const roundTrip = templateInstanceToForm(instance, { repos: [] });
  for (const key of Object.keys(form)) {
    if (key === "repos") assert.deepEqual(roundTrip.repos.map(({ url, ref }) => ({ url, ref })), form.repos.map(({ url, ref }) => ({ url, ref })));
    else assert.deepEqual(roundTrip[key], form[key], key);
  }
});


test("saved config reference is retained for personal templates and removed for shared templates", () => {
  const instance = { restoreConfigFromId: "config-id" };
  assert.equal(buildTemplatePayload({ name: "Personal", instance }).instance.restoreConfigFromId, "config-id");
  assert.deepEqual(buildTemplatePayload({ name: "Shared", shared: true, instance }).instance, {});
});


test("editing a template preserves default repositories and its separate allowed list", () => {
  const payload = buildTemplatePayload({
    name: "Existing",
    instance: { repos: [{ url: "git@example.com:defaults/repo", ref: "main" }] },
    modes: { repos: { mode: "optional", allowedMode: "list" } },
    repoRows: [{ url: "git@example.com:allowed/one" }, { url: "git@example.com:allowed/two", ref: "release" }],
  });
  assert.deepEqual(payload.instance.repos, [{ url: "git@example.com:defaults/repo", ref: "main" }]);
  assert.deepEqual(payload.parameters, [{ field: "repos", required: false, allowed: [{ url: "git@example.com:allowed/one" }, { url: "git@example.com:allowed/two", branch: "release" }] }]);
});

test("template editor payload round trips credential needs and open gateway", () => {
  const existing = [{ field: "credentials", needs: [{ id: "model", label: "Model API key", kind: "env", anyKeys: ["ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"], help: "Create one first." }] }, { field: "llmGateway" }];
  const editorNeeds = existing[0].needs.map((need) => ({ ...need, key: need.id, anyKeys: need.anyKeys.join(", "), envVar: "", help: need.help || "", required: false }));
  const body = buildTemplatePayload({ name: "Existing", instance: {}, credentialNeeds: editorNeeds, gatewayOpen: true });
  assert.deepEqual(body.parameters, existing);
});

test("template editor and save-as payload store toolbox catalog name rather than resolved image", () => {
  const instance = { toolsImageRepository: "catalog/repo", toolsImageTag: "tag", capabilities: { toolbox: { delivery: "copy" } } };
  assert.deepEqual(templateInstanceWithToolboxName(instance, "Minimal"), { capabilities: { toolbox: { delivery: "copy", image: "Minimal" } } });
  assert.deepEqual(instance.capabilities.toolbox, { delivery: "copy" });
});

test("workspaceVolume: not chosen (empty string) stays unset in a task template", () => {
  const payload = buildTemplatePayload({ name: "T", instance: { mode: "task", workspaceVolume: "" } });
  assert.equal(Object.hasOwn(payload.instance, "workspaceVolume"), false);
});

test("workspaceVolume: dropped from a persistent-agent template", () => {
  const payload = buildTemplatePayload({ name: "T", instance: { mode: "persistent", workspaceVolume: "persistent" } });
  assert.equal(Object.hasOwn(payload.instance, "workspaceVolume"), false);
});

test("workspaceVolume: ephemeral is stored as-is in template", () => {
  const payload = buildTemplatePayload({ name: "T", instance: { mode: "task", workspaceVolume: "ephemeral" } });
  assert.equal(payload.instance.workspaceVolume, "ephemeral");
});

test("workspaceVolume: persistent is stored as-is in template", () => {
  const payload = buildTemplatePayload({ name: "T", instance: { mode: "task", workspaceVolume: "persistent" } });
  assert.equal(payload.instance.workspaceVolume, "persistent");
});

test("workspaceVolume: absent field stays absent in template", () => {
  const payload = buildTemplatePayload({ name: "T", instance: {} });
  assert.equal(Object.hasOwn(payload.instance, "workspaceVolume"), false);
});

test("keepHomeFolders: kept for persistent-agent template", () => {
  const payload = buildTemplatePayload({ name: "T", instance: { mode: "persistent", keepHomeFolders: [".config"] } });
  assert.deepEqual(payload.instance.keepHomeFolders, [".config"]);
});

test("keepHomeFolders: kept for template with no mode (persistent default)", () => {
  const payload = buildTemplatePayload({ name: "T", instance: { keepHomeFolders: [".config"] } });
  assert.deepEqual(payload.instance.keepHomeFolders, [".config"]);
});

test("keepHomeFolders: removed for task-agent template", () => {
  const payload = buildTemplatePayload({ name: "T", instance: { mode: "task", keepHomeFolders: [".config"] } });
  assert.equal(Object.hasOwn(payload.instance, "keepHomeFolders"), false);
});

test("template payload keeps Terminal and Browser protection modes", () => {
  const payload = buildTemplatePayload({
    name: "Protected URLs",
    instance: {
      capabilities: {
        terminal: { tty: { external: true, host: "tty.example", auth: "agenthive" } },
        browser: { web: { external: true, host: "browser.example", auth: "password" } },
      },
    },
  });
  assert.deepEqual(payload.instance.capabilities, {
    terminal: { tty: { external: true, auth: "agenthive" } },
    browser: { web: { external: true, auth: "password" } },
  });
});
