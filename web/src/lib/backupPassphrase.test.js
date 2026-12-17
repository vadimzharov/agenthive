import test from "node:test";
import assert from "node:assert/strict";
import { generatePassphrase } from "./backupPassphrase.js";

// Node 19+ has globalThis.crypto with getRandomValues, so no mock needed.

test("generatePassphrase produces 8 groups of 4 base32 characters", () => {
  const pp = generatePassphrase();
  const parts = pp.split("-");
  assert.strictEqual(parts.length, 8);
  for (const part of parts) {
    assert.strictEqual(part.length, 4);
    assert.match(part, /^[a-z2-7]{4}$/);
  }
});

test("generatePassphrase is exactly 39 characters long", () => {
  assert.strictEqual(generatePassphrase().length, 39);
});

test("generatePassphrase produces different values on each call", () => {
  const a = generatePassphrase();
  const b = generatePassphrase();
  assert.notStrictEqual(a, b);
});
