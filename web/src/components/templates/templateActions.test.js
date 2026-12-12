import test from "node:test";
import assert from "node:assert/strict";
import { templateActions } from "./templateActions.js";

const user = { subject: "local:alice", role: "user" };
const admin = { subject: "local:admin", role: "admin" };

test("owners manage personal templates; anyone can duplicate", () => {
  assert.deepEqual(templateActions({ owner: user.subject, shared: false }, user), { use: false, edit: true, duplicate: true, share: false, delete: true });
  assert.deepEqual(templateActions({ owner: "local:bob", shared: false }, user), { use: false, edit: false, duplicate: true, share: false, delete: false });
});

test("shared templates are read-only for users and manageable by admins", () => {
  assert.deepEqual(templateActions({ owner: "local:admin", shared: true }, user), { use: false, edit: false, duplicate: true, share: false, delete: false });
  assert.deepEqual(templateActions({ owner: "local:alice", shared: true }, admin), { use: false, edit: true, duplicate: true, share: true, delete: true });
});

test("admins can manage their personal templates and auth-none ownership", () => {
  assert.equal(templateActions({ owner: admin.subject, shared: false }, admin).edit, true);
  assert.equal(templateActions({ owner: "none:", shared: false }, { role: "admin", mode: "none" }).delete, true);
});
