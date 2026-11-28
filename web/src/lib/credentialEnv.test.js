import test from "node:test";
import assert from "node:assert/strict";
import { insertPastedRows, parseEnvPaste, serializeEnvRows, validateEnvRows } from "./credentialEnv.js";

test("paste splits at first equals", () => assert.deepEqual(parseEnvPaste("TOKEN=a=b=c")[0], { key: "TOKEN", value: "a=b=c", unchanged: false }));
test("multi-line paste creates one row per key and preserves equals in values", () => assert.deepEqual(parseEnvPaste("TOKEN=a=b\nOTHER=value\r\n"), [{ key: "TOKEN", value: "a=b", unchanged: false }, { key: "OTHER", value: "value", unchanged: false }]));
test("rows reject invalid and duplicate keys", () => {
  assert.match(validateEnvRows([{ key: "bad-key" }]), /Invalid/);
  assert.match(validateEnvRows([{ key: "A" }, { key: "A" }]), /Duplicate/);
});
test("unchanged rows serialize as null", () => assert.deepEqual(serializeEnvRows([{ key: "OLD", value: "", unchanged: true }, { key: "NEW", value: "x", unchanged: false }]), { OLD: null, NEW: "x" }));

test("paste replaces a new empty row", () => {
  assert.deepEqual(insertPastedRows([{ key: "", value: "", unchanged: false }], 0, "A=one\nB=two"), [
    { key: "A", value: "one", unchanged: false },
    { key: "B", value: "two", unchanged: false },
  ]);
});
test("paste inserts after a filled row and preserves order", () => {
  const before = { key: "BEFORE", value: "x", unchanged: false };
  const target = { key: "TARGET", value: "y", unchanged: false };
  const after = { key: "AFTER", value: "z", unchanged: false };
  assert.deepEqual(insertPastedRows([before, target, after], 1, "PASTE_A=1\nPASTE_B=2"), [
    before, target,
    { key: "PASTE_A", value: "1", unchanged: false },
    { key: "PASTE_B", value: "2", unchanged: false },
    after,
  ]);
});
