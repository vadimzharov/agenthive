import assert from "node:assert/strict";
import test from "node:test";
import { createFailureBanner, createFailureDetail, hintFor, retryFailureText } from "./statusErrors.js";

test("create failure banner includes the failed repository and git error", () => {
  const step = { name: "Helm release", items: [{ state: "Failed", name: "git@github.com:team/repo.git", error: "fatal: repository not found" }] };
  assert.equal(createFailureDetail(step), "couldn't clone git@github.com:team/repo.git: fatal: repository not found");
  assert.equal(createFailureBanner(step), "Creating failed at \"Helm release\": couldn't clone git@github.com:team/repo.git: fatal: repository not found");
  assert.equal(createFailureBanner({ name: "Helm release" }), "Creating failed at \"Helm release\"");
});

test("retry banner carries its last error", () => {
  assert.equal(retryFailureText("cloning git@github.com:team/repo.git: Permission denied (publickey)."), "The last attempt failed: cloning git@github.com:team/repo.git: Permission denied (publickey).");
});

test("changed host key gets its specific hint before the generic verification hint", () => {
  for (const error of ["REMOTE HOST IDENTIFICATION HAS CHANGED", "Host key for github.com has changed"] ) {
    const hint = hintFor(error);
    assert.match(hint, /known_hosts/);
    assert.match(hint, /DNS/);
  }
  assert.match(hintFor("Host key verification failed"), /isn't trusted/);
});
