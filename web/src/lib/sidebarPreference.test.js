import { test } from "node:test";
import assert from "node:assert/strict";
import { readSidebarCollapsed, writeSidebarCollapsed, SIDEBAR_COLLAPSED_KEY } from "./sidebarPreference.js";

test("sidebar defaults to expanded and persists both states", () => {
  const values = new Map();
  const storage = {
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, value) => values.set(key, value),
  };

  assert.equal(readSidebarCollapsed(storage), false);
  writeSidebarCollapsed(true, storage);
  assert.equal(values.get(SIDEBAR_COLLAPSED_KEY), "1");
  assert.equal(readSidebarCollapsed(storage), true);
  writeSidebarCollapsed(false, storage);
  assert.equal(values.get(SIDEBAR_COLLAPSED_KEY), "0");
  assert.equal(readSidebarCollapsed(storage), false);
});

test("throwing storage falls back to expanded", () => {
  const storage = {
    getItem() { throw new Error("storage unavailable"); },
    setItem() { throw new Error("storage unavailable"); },
  };

  assert.equal(readSidebarCollapsed(storage), false);
  assert.doesNotThrow(() => writeSidebarCollapsed(true, storage));
});
