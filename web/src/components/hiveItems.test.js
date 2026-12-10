import { test } from "node:test";
import assert from "node:assert/strict";
import { harnessHexItems, MAX_HARNESS_HEXES } from "./hiveItems.js";

const catalog = [
  { id: "agenthive-access", hiveLabel: "AH", displayName: "AgentHive access" },
  { id: "browser", hiveLabel: "BROWSER", displayName: "Browser" },
  { id: "web-share", hiveLabel: "SHARE", displayName: "Web share" },
  { id: "terminal", hiveLabel: "TTY", displayName: "Terminal" },
];
const skills = new Map([
  ["shown", { name: "shown", showOnHive: true, hiveLabel: "DOCS", description: "Visible skill" }],
  ["hidden", { name: "hidden", showOnHive: false, hiveLabel: "HIDE" }],
]);

test("items follow catalog order and labels come from catalog", () => {
  const items = harnessHexItems({ capabilities: { "web-share": {}, browser: {}, "agenthive-access": {} }, catalog });
  assert.deepEqual(items.map((item) => item.id), ["agenthive-access", "browser", "web-share"]);
  assert.deepEqual(items.map((item) => item.label), ["AH", "BROWSER", "SHARE"]);
});

test("intrinsic terminal is included for Claude Code and Codex definitions", () => {
  for (const name of ["claude", "codex"]) {
    const items = harnessHexItems({ catalog, definition: { name, interactive: { terminal: true } } });
    assert.deepEqual(items.map((item) => item.id), ["terminal"]);
  }
});

test("removed capability stays at catalog index and added item uses catalog index", () => {
  const items = harnessHexItems({ capabilities: { browser: {} }, baselineCapabilities: { "agenthive-access": {}, browser: {} }, editing: true, catalog });
  assert.deepEqual(items.map(({ id, added, removed }) => [id, added, removed]), [
    ["agenthive-access", false, true], ["browser", false, false],
  ]);
  const withAdded = harnessHexItems({ capabilities: { "web-share": {}, browser: {}, "agenthive-access": {} }, editing: true, catalog });
  assert.equal(withAdded[2].id, "web-share");
  assert.equal(withAdded[2].added, true);
});

test("only Hive-enabled custom skills appear, in attached order", () => {
  const items = harnessHexItems({ customSkills: ["hidden", "shown"], catalog, skillsByName: skills });
  assert.deepEqual(items.map((item) => item.id), ["shown"]);
});

test("overflow is a shared +N item listing the remaining items", () => {
  const many = Array.from({ length: MAX_HARNESS_HEXES + 2 }, (_, i) => ({ id: `cap-${i}`, hiveLabel: `C${i}` }));
  const items = harnessHexItems({ capabilities: Object.fromEntries(many.map((cap) => [cap.id, {}])), catalog: many });
  assert.equal(items.length, MAX_HARNESS_HEXES);
  assert.equal(items.at(-1).label, "+3");
  assert.equal(items.at(-1).rest.length, 3);
});

test("saved map and non-editing preview produce identical items", () => {
  const input = { capabilities: { browser: {}, "web-share": {} }, customSkills: ["shown", "hidden"], catalog, skillsByName: skills };
  const mapItems = harnessHexItems(input);
  const previewItems = harnessHexItems({ ...input, editing: false });
  assert.deepEqual(previewItems, mapItems);
});
