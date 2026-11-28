import test from "node:test";
import assert from "node:assert/strict";
import { parseEnvPaste, serializeEnvRows, validateEnvRows } from "./credentialEnv.js";

test("paste splits at first equals", () => assert.deepEqual(parseEnvPaste("TOKEN=a=b=c")[0], { key: "TOKEN", value: "a=b=c", unchanged: false }));
test("multi-line paste creates one row per key and preserves equals in values", () => assert.deepEqual(parseEnvPaste("TOKEN=a=b\nOTHER=value\r\n"), [{ key: "TOKEN", value: "a=b", unchanged: false }, { key: "OTHER", value: "value", unchanged: false }]));
test("rows reject invalid and duplicate keys", () => {
  assert.match(validateEnvRows([{ key: "bad-key" }]), /Invalid/);
  assert.match(validateEnvRows([{ key: "A" }, { key: "A" }]), /Duplicate/);
});
test("unchanged rows serialize as null", () => assert.deepEqual(serializeEnvRows([{ key: "OLD", value: "", unchanged: true }, { key: "NEW", value: "x", unchanged: false }]), { OLD: null, NEW: "x" }));
