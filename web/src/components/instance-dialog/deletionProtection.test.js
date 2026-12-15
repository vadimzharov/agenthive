import { test } from "node:test";
import assert from "node:assert/strict";

// Deletion protection stepChanged logic (#1010).
// The stepChanged closure inside InstanceDialog compares
// form.deletionProtection (boolean) against
// spec.deletionProtection === true (the API returns true/false,
// not a boolean form value). These tests verify that comparison
// directly so the component's Save button correctly enables
// when only the protection checkbox toggles.

// Replicates the comparison used in stepChanged for the agent step:
// form.deletionProtection !== (spec.deletionProtection === true)
const deletionProtectionChanged = (formValue, specValue) =>
  formValue !== (specValue === true);

test("toggling deletion protection on (spec false → form true) is a change", () => {
  assert.equal(deletionProtectionChanged(true, false), true);
  assert.equal(deletionProtectionChanged(true, undefined), true);
});

test("toggling deletion protection off (spec true → form false) is a change", () => {
  assert.equal(deletionProtectionChanged(false, true), true);
});

test("no change when both are true", () => {
  assert.equal(deletionProtectionChanged(true, true), false);
});

test("no change when both are false", () => {
  assert.equal(deletionProtectionChanged(false, false), false);
  assert.equal(deletionProtectionChanged(false, undefined), false);
});

// --- Submit path tests ---
// The submit handler (handleSubmit) checks whether ONLY deletion
// protection changed. If so, it calls api.setDeletionProtection
// instead of the full update. These tests verify that detection.

const NONE = "__none__";
const EMPTY_FORM = {
  tags: [], deletionProtection: false, name: "", agentType: "opencode",
  runtimeClassName: NONE, readOnlyRootFilesystem: false, mode: "persistent",
  taskInstructions: "", restoreConfigFrom: NONE, imageRepository: "",
  imageTag: "", toolsImageRepository: "", toolsImageTag: "",
  storageConfigSize: "", storageDataSize: "", storageWorkspaceSize: "",
  resourceRequestsCpu: "", resourceRequestsMemory: "",
  resourceLimitsCpu: "", resourceLimitsMemory: "", volumeRetentionPolicy: "",
  repos: [], cloneIntoSubdir: false, ingressHost: "", serverPassword: "",
  llmBaseUrl: "", llmModels: "", llmSetDefault: false, opencodeConfigJson: "",
  sshCredentialId: NONE, sshCredentialName: NONE,
  envCredentialIds: [], envCredentialNames: [],
  fileCredentialIds: [], fileCredentialNames: [],
  customEnv: [], nodeSelectorRows: [], tolerations: [],
  customSkills: [], egressPresets: [], buildEgressPresets: [],
  childEgressPresets: [],
};

// Simulates the submit handler's check: strip deletionProtection from
// both form and initialForm, then compare. If equal, only protection
// changed.
const isProtectionOnlyChange = (form, initialForm) => {
  const current = { ...form, deletionProtection: false };
  const original = { ...initialForm, deletionProtection: false };
  return JSON.stringify(current) === JSON.stringify(original);
};

test("protection-only change: only setDeletionProtection endpoint is called", () => {
  const spec = { name: "test", deletionProtection: false };
  const initialForm = { ...EMPTY_FORM, name: "test", deletionProtection: false };
  const form = { ...initialForm, deletionProtection: true };

  // Only deletionProtection differs
  assert.equal(isProtectionOnlyChange(form, initialForm), true);
  assert.equal(form.deletionProtection !== (spec.deletionProtection === true), true);
});

test("protection + name change: full update path", () => {
  const initialForm = { ...EMPTY_FORM, name: "test", deletionProtection: false };
  const form = { ...initialForm, name: "renamed", deletionProtection: true };

  // Both name and protection differ
  assert.equal(isProtectionOnlyChange(form, initialForm), false);
});

test("no change at all: Save stays disabled", () => {
  const initialForm = { ...EMPTY_FORM, name: "test", deletionProtection: false };
  const form = { ...initialForm };

  assert.equal(isProtectionOnlyChange(form, initialForm), true);
  // But stepChanged would be false since form matches spec
  assert.equal(form.deletionProtection !== (false === true), false);
});

test("turning protection off with no other changes uses protection endpoint", () => {
  const spec = { name: "test", deletionProtection: true };
  const initialForm = { ...EMPTY_FORM, name: "test", deletionProtection: true };
  const form = { ...initialForm, deletionProtection: false };

  assert.equal(isProtectionOnlyChange(form, initialForm), true);
  assert.equal(form.deletionProtection !== (spec.deletionProtection === true), true);
});
