import test from "node:test";
import assert from "node:assert/strict";
import { templateActions } from "./templateActions.js";

const user = { subject: "local:alice", role: "user" };
const admin = { subject: "local:admin", role: "admin" };

test("owners manage personal templates; anyone can duplicate", () => {
  assert.deepEqual(templateActions({ owner: user.subject, shared: false }, user), { use: true, edit: true, duplicate: true, share: false, delete: true, reset: false, hide: false, show: false });
  assert.deepEqual(templateActions({ owner: "local:bob", shared: false }, user), { use: true, edit: false, duplicate: true, share: false, delete: false, reset: false, hide: false, show: false });
});

test("shared templates are read-only for users and manageable by admins", () => {
  assert.deepEqual(templateActions({ owner: "local:admin", shared: true }, user), { use: true, edit: false, duplicate: true, share: false, delete: false, reset: false, hide: false, show: false });
  assert.deepEqual(templateActions({ owner: "local:alice", shared: true }, admin), { use: true, edit: true, duplicate: true, share: true, delete: true, reset: false, hide: false, show: false });
});

test("admins can manage their personal templates and auth-none ownership", () => {
  assert.equal(templateActions({ owner: admin.subject, shared: false }, admin).edit, true);
  assert.equal(templateActions({ owner: "none:", shared: false }, { role: "admin", mode: "none" }).delete, true);
});

test("built-ins are admin editable, resettable, hideable, and never deletable or shareable", () => {
  const builtIn = { id: "orchestrator", builtIn: true, owner: "agenthive:builtin", shared: false };
  assert.deepEqual(templateActions(builtIn, user), { use: true, edit: false, duplicate: true, share: false, delete: false, reset: false, hide: false, show: false });
  assert.deepEqual(templateActions(builtIn, admin), { use: true, edit: true, duplicate: true, share: false, delete: false, reset: false, hide: true, show: false });
  assert.equal(templateActions({ ...builtIn, edited: true }, admin).reset, true);
  assert.equal(templateActions({ ...builtIn, newerBuiltInAvailable: true }, admin).reset, true);
  assert.equal(templateActions({ ...builtIn, hidden: true }, admin).show, true);
  assert.equal(templateActions({ ...builtIn, hidden: true }, admin).use, false);
});
