import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

test("Internal TLS tile exposes the rotation confirmation and status controls", async () => {
  const source = await readFile(new URL("./settings/StatusGroup.jsx", import.meta.url), "utf8");
  for (const text of [
    "Rotate the in-cluster CA?",
    "A CA switch is in progress.",
    "cert-manager manages this certificate.",
    "CA rotation in progress",
    "CA expires",
    "Automatic rotation",
    "Agents trust both CAs until 24 hours after the switch.",
  ]) {
    assert.ok(source.includes(text), `Internal TLS tile should include ${text}`);
  }
  assert.match(source, /disabled={!status\.rotationAvailable \|\| busy}/);
});
