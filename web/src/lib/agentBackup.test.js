import test from "node:test";
import assert from "node:assert/strict";
import { formatBackupBytes } from "./agentBackup.js";

test("backup sizes use readable binary units", () => {
  assert.equal(formatBackupBytes(1024), "1 KiB");
  assert.equal(formatBackupBytes(1024 ** 2), "1.0 MiB");
  assert.equal(formatBackupBytes(1.5 * 1024 ** 3), "1.5 GiB");
});
