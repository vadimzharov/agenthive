import test from "node:test";
import assert from "node:assert/strict";
import { api, withJSONContentType } from "./api.js";

async function captureRequest(call) {
  const original = globalThis.fetch;
  let seen;
  globalThis.fetch = async (url, options) => { seen = { url, options }; return new Response("{}", { status: 200 }); };
  try { await call(); } finally { globalThis.fetch = original; }
  return seen;
}

test("requests with a JSON body are labelled as JSON", async () => {
  for (const call of [
    () => api.createSandboxPermissionSet({ name: "a" }),
    () => api.updateSandboxPermissionSet("a", { name: "a" }),
    () => api.setTemplateHidden("t", true),
  ]) {
    const { options } = await captureRequest(call);
    assert.equal(new Headers(options.headers).get("Content-Type"), "application/json");
  }
});

test("an explicit Content-Type and requests without a body stay as they are", () => {
  const explicit = withJSONContentType({ method: "PUT", body: "x", headers: { "Content-Type": "text/plain" } });
  assert.equal(new Headers(explicit.headers).get("Content-Type"), "text/plain");
  const noBody = { method: "DELETE" };
  assert.equal(withJSONContentType(noBody), noBody);
  assert.equal(withJSONContentType(undefined), undefined);
});
