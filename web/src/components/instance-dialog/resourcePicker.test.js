import test from "node:test";
import assert from "node:assert/strict";
import { canSelectPickerItem, filterPickerItems, selectedPickerNames } from "./resourcePicker.js";

const items = [
  { id: "one", name: "Alpha", shared: false, description: "first file" },
  { id: "two", name: "Beta", shared: true, description: "second file" },
];

test("filterPickerItems searches case-insensitively and combines ownership filters", () => {
  assert.deepEqual(filterPickerItems(items, "FIRST", "Mine", (item) => `${item.name} ${item.description}`, () => ""), [items[0]]);
  assert.deepEqual(filterPickerItems(items, "", "Shared", (item) => item.name, () => ""), [items[1]]);
});

test("filterPickerItems supports picker-specific categories", () => {
  const skills = [{ name: "Hive skill", hive: true }, { name: "Personal skill", hive: false }];
  assert.deepEqual(filterPickerItems(skills, "", "On Hive", (item) => item.name, (item) => item.hive ? "On Hive" : ""), [skills[0]]);
});

test("selectedPickerNames follows the current checked selection, including unchecking", () => {
  assert.deepEqual(selectedPickerNames(items, ["one", "two"], (item) => item.id, (item) => item.name), ["Alpha", "Beta"]);
  assert.deepEqual(selectedPickerNames(items, ["two"], (item) => item.id, (item) => item.name), ["Beta"]);
});

test("canSelectPickerItem disables only new selections when the limit is reached", () => {
  assert.equal(canSelectPickerItem(["one", "two"], "one", 2), true);
  assert.equal(canSelectPickerItem(["one", "two"], "three", 2), false);
  assert.equal(canSelectPickerItem(["one"], "two", 2), true);
});
