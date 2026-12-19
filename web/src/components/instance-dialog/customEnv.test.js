import { test } from "node:test";
import assert from "node:assert/strict";
import { customEnvDiff, customEnvPayload, validateCustomEnvRows } from "./customEnv.js";

test("custom env update omits unchanged values and sends replacements or an empty list", () => {
  const baseline = [{ name: "FOO", value: "bar" }];
  assert.deepStrictEqual(customEnvPayload(baseline, baseline), {});
  assert.deepStrictEqual(customEnvPayload([{ name: "FOO", value: "baz" }], baseline), { env: [{ name: "FOO", value: "baz" }] });
  assert.deepStrictEqual(customEnvPayload([], baseline), { env: [] });
  assert.deepStrictEqual(customEnvPayload([], [], true), { env: [] });
});

test("custom env validation checks syntax, duplicate names, count, and UTF-8 byte limit", () => {
  assert.equal(validateCustomEnvRows([{ name: "FOO_2", value: "bar" }]), "");
  assert.match(validateCustomEnvRows([{ name: "2BAD", value: "" }]), /name must match/);
  assert.match(validateCustomEnvRows([{ name: "A", value: "1" }, { name: "A", value: "2" }]), /duplicated/);
  assert.match(validateCustomEnvRows(Array.from({ length: 11 }, (_, i) => ({ name: `V${i}`, value: "" }))), /at most 10/);
  assert.match(validateCustomEnvRows([{ name: "BIG", value: "a".repeat(4097) }]), /at most 4 KiB/);
  assert.match(validateCustomEnvRows([{ name: "BIG", value: "é".repeat(2049) }]), /at most 4 KiB/);
});

test("custom env diff reports names and statuses without exposing values", () => {
  const rows = customEnvDiff(
    [{ name: "KEEP", value: "secret-old" }, { name: "REMOVE", value: "secret" }, { name: "CHANGE", value: "old" }],
    [{ name: "KEEP", value: "secret-old" }, { name: "CHANGE", value: "new-secret" }, { name: "ADD", value: "new-secret" }],
  );
  assert.deepStrictEqual(rows, [
    { name: "REMOVE", kind: "removed" },
    { name: "CHANGE", kind: "changed" },
    { name: "ADD", kind: "added" },
  ]);
  assert.ok(!JSON.stringify(rows).includes("secret"));
});

test("a bulk-text parse error blocks the step with its line message", () => {
  assert.equal(validateCustomEnvRows([{ name: "", value: "", bulkError: "Line 3: expected KEY=VALUE" }]), "Line 3: expected KEY=VALUE");
});
