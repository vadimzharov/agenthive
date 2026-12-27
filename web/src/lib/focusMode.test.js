import test from "node:test";
import assert from "node:assert/strict";
import { FOCUS_MODE_KEY, FOCUS_PILL_FADE_DELAY_MS, focusAvailableForTab, focusChromeForTab, readFocusMode, writeFocusMode, shouldFadeFocusPill, focusPillOpacity } from "./focusMode.js";

test("focus mode is available on terminal, shell, browser and IDE tabs", () => {
  for (const tab of ["terminal", "shell", "browser", "ide"]) assert.equal(focusAvailableForTab(tab), true);
  assert.equal(focusAvailableForTab("status"), false);
});

test("IDE focus mode uses an in-flow bar; other tabs keep the pill", () => {
  assert.equal(focusChromeForTab("ide"), "bar");
  assert.equal(focusChromeForTab("terminal"), "pill");
});

function storage(initial = null) {
  const values = new Map(initial ? [[FOCUS_MODE_KEY, initial]] : []);
  return { getItem: (key) => values.get(key) ?? null, setItem: (key, value) => values.set(key, value) };
}

test("focus mode preference defaults off and persists both states", () => {
  const saved = storage();
  assert.equal(readFocusMode(saved), false);
  writeFocusMode(true, saved);
  assert.equal(readFocusMode(saved), true);
  writeFocusMode(false, saved);
  assert.equal(readFocusMode(saved), false);
});

test("focus pill fades after two seconds unless reduced motion is enabled", () => {
  assert.equal(shouldFadeFocusPill(FOCUS_PILL_FADE_DELAY_MS - 1), false);
  assert.equal(shouldFadeFocusPill(FOCUS_PILL_FADE_DELAY_MS), true);
  assert.equal(shouldFadeFocusPill(FOCUS_PILL_FADE_DELAY_MS * 2, true), false);
});

test("focus pill returns to solid near the pointer or while focused", () => {
  assert.equal(focusPillOpacity(true), 0.18);
  assert.equal(focusPillOpacity(true, true), 1);
  assert.equal(focusPillOpacity(true, false, true), 1);
  assert.equal(focusPillOpacity(false), 1);
});
