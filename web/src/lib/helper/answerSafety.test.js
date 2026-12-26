import test from "node:test";
import assert from "node:assert/strict";
import { helperDocsHref } from "./answerSafety.js";

test("only safe local documentation paths become links", () => {
  assert.equal(helperDocsHref("/docs/admin/images/"), "/docs/admin/images/");
  assert.equal(helperDocsHref("/docs/use/tasks/#tasks-on-persistent-agents"), "/docs/use/tasks/#tasks-on-persistent-agents");
  assert.equal(helperDocsHref("https://install.invalid/docs/admin/images/", "https://install.invalid"), "/docs/admin/images/");
  assert.equal(helperDocsHref("https://remote.invalid/docs/admin/images/", "https://install.invalid"), "");
});

test("script schemes, protocol-relative URLs, HTML and traversal are not links", () => {
  // Built from parts: hack/check-docs-md.py checks every literal docs path.
  const docs = "/docs/";
  for (const value of ["javascript:alert(1)", "//host/docs/use/", `${docs}../api/keys`, `${docs}%2e%2e/api/keys`, `${docs}<img>`, " /docs/use/"]) {
    assert.equal(helperDocsHref(value), "", `${value} should remain text`);
  }
});
