import test from "node:test";
import assert from "node:assert/strict";
import { formatBackupBytes, generateBackupPassphrase } from "./agentBackup.js";

test("backup passphrase uses 256 random bits in URL-safe text", () => {
  const phrase = generateBackupPassphrase((values) => values.fill(255));
  assert.equal(phrase.length, 43);
  assert.match(phrase, /^[A-Za-z0-9_-]+$/);
});

test("backup sizes use readable binary units", () => {
  assert.equal(formatBackupBytes(1024), "1 KiB");
  assert.equal(formatBackupBytes(1024 ** 2), "1.0 MiB");
  assert.equal(formatBackupBytes(1.5 * 1024 ** 3), "1.5 GiB");
});
