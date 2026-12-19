import test from "node:test";
import assert from "node:assert/strict";
import {
  insertPastedRows,
  parseEnvPaste,
  serializeEnvRows,
  validateEnvRows,
  formatEnvLines,
  firstMultiLineKey,
} from "./credentialEnv.js";

/* ---- existing behaviour (must not regress) ---- */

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

/* ---- extended parser: comments, export, quotes, CRLF ---- */

test("blank lines are ignored", () => {
  assert.deepEqual(parseEnvPaste("A=1\n\nB=2\n\n"), [
    { key: "A", value: "1", unchanged: false },
    { key: "B", value: "2", unchanged: false },
  ]);
});

test("lines starting with # are comments and ignored", () => {
  assert.deepEqual(parseEnvPaste("# comment\nA=1\n  # indented comment\nB=2"), [
    { key: "A", value: "1", unchanged: false },
    { key: "B", value: "2", unchanged: false },
  ]);
});

test("optional leading export is stripped", () => {
  assert.deepEqual(parseEnvPaste("export A=1\nexport B=2\nC=3"), [
    { key: "A", value: "1", unchanged: false },
    { key: "B", value: "2", unchanged: false },
    { key: "C", value: "3", unchanged: false },
  ]);
});

test("double-quoted values have quotes removed", () => {
  assert.deepEqual(parseEnvPaste('A="hello world"'), [
    { key: "A", value: "hello world", unchanged: false },
  ]);
});

test("single-quoted values have quotes removed", () => {
  assert.deepEqual(parseEnvPaste("A='hello world'"), [
    { key: "A", value: "hello world", unchanged: false },
  ]);
});

test("mismatched quotes are kept as-is", () => {
  assert.deepEqual(parseEnvPaste('A="hello\'' ), [
    { key: "A", value: '"hello\'', unchanged: false },
  ]);
});

test("CRLF line endings are accepted", () => {
  assert.deepEqual(parseEnvPaste("A=1\r\nB=2\r\n"), [
    { key: "A", value: "1", unchanged: false },
    { key: "B", value: "2", unchanged: false },
  ]);
});

test("first = splits key from value; later = belong to value", () => {
  assert.deepEqual(parseEnvPaste("A=a=b=c"), [
    { key: "A", value: "a=b=c", unchanged: false },
  ]);
});

test("parse error carries 1-based line number", () => {
  try {
    parseEnvPaste("A=1\nbadline\nC=3");
    assert.fail("should have thrown");
  } catch (err) {
    assert.match(err.message, /Line 2:/);
  }
});

test("empty value is allowed", () => {
  assert.deepEqual(parseEnvPaste("A="), [
    { key: "A", value: "", unchanged: false },
  ]);
});

test("value with leading spaces is preserved (trailing trimmed by line trim)", () => {
  assert.deepEqual(parseEnvPaste("A= hello "), [
    { key: "A", value: " hello", unchanged: false },
  ]);
});
test("quoted value preserves leading/trailing spaces", () => {
  assert.deepEqual(parseEnvPaste('A=" hello "'), [
    { key: "A", value: " hello ", unchanged: false },
  ]);
});

/* ---- formatEnvLines ---- */

test("formatEnvLines produces KEY=VALUE lines", () => {
  assert.equal(
    formatEnvLines([
      { key: "A", value: "1" },
      { key: "B", value: "2" },
    ]),
    "A=1\nB=2",
  );
});

test("formatEnvLines drops empty-key rows", () => {
  assert.equal(
    formatEnvLines([
      { key: "", value: "" },
      { key: "A", value: "1" },
    ]),
    "A=1",
  );
});

test("formatEnvLines quotes values with leading/trailing spaces", () => {
  assert.equal(formatEnvLines([{ key: "A", value: " hello " }]), 'A=" hello "');
});

test("formatEnvLines quotes values containing #", () => {
  assert.equal(formatEnvLines([{ key: "A", value: "hello#world" }]), 'A="hello#world"');
});

test("formatEnvLines does not quote plain values", () => {
  assert.equal(formatEnvLines([{ key: "A", value: "hello" }]), "A=hello");
});

test("formatEnvLines handles empty value", () => {
  assert.equal(formatEnvLines([{ key: "A", value: "" }]), "A=");
});

/* ---- round-trip: fields → bulk → fields ---- */

test("round-trip preserves normal rows", () => {
  const rows = [
    { key: "A", value: "1" },
    { key: "B", value: "hello" },
    { key: "C", value: "a=b" },
  ];
  const text = formatEnvLines(rows);
  const parsed = parseEnvPaste(text);
  assert.deepEqual(parsed.map(({ key, value }) => ({ key, value })), rows);
});

test("round-trip preserves quoted values", () => {
  const rows = [
    { key: "A", value: " hello " },
    { key: "B", value: "hello#world" },
  ];
  const text = formatEnvLines(rows);
  const parsed = parseEnvPaste(text);
  assert.deepEqual(parsed.map(({ key, value }) => ({ key, value })), rows);
});

test("round-trip drops empty rows", () => {
  const rows = [
    { key: "", value: "" },
    { key: "A", value: "1" },
    { key: "", value: "" },
  ];
  const text = formatEnvLines(rows);
  const parsed = parseEnvPaste(text);
  assert.deepEqual(parsed, [{ key: "A", value: "1", unchanged: false }]);
});

/* ---- firstMultiLineKey ---- */

test("firstMultiLineKey returns first offending key", () => {
  assert.equal(
    firstMultiLineKey([
      { key: "A", value: "hello" },
      { key: "B", value: "line1\nline2" },
      { key: "C", value: "x\ny\nz" },
    ]),
    "B",
  );
});

test("firstMultiLineKey returns null when no multi-line values", () => {
  assert.equal(
    firstMultiLineKey([
      { key: "A", value: "hello" },
      { key: "B", value: "" },
    ]),
    null,
  );
});

test("bulk text round trip keeps values that are themselves quoted", () => {
  const rows = [
    { key: "A", value: '"abc"' },
    { key: "B", value: "'x y'" },
    { key: "C", value: "  padded  " },
    { key: "D", value: "a=b=c" },
    { key: "E", value: "has # hash" },
  ];
  const back = parseEnvPaste(formatEnvLines(rows)).map(({ key, value }) => ({ key, value }));
  assert.deepEqual(back, rows);
});
