import { test } from "node:test";
import assert from "node:assert/strict";
import { getHiveHexBounds, HIVE_PREVIEW_FRAME, HIVE_HEX_SIZE } from "./hivePreviewLayout.js";

const RING1 = [
  { q: 1, r: -1 }, { q: 1, r: 0 }, { q: 0, r: 1 },
  { q: -1, r: 1 }, { q: -1, r: 0 }, { q: 0, r: -1 },
];

const RING2 = [
  { q: 1, r: -2 }, { q: 2, r: -2 }, { q: 2, r: -1 }, { q: 2, r: 0 },
  { q: 1, r: 1 }, { q: 0, r: 2 }, { q: -1, r: 2 }, { q: -2, r: 2 },
  { q: -2, r: 1 }, { q: -2, r: 0 }, { q: -1, r: -1 }, { q: 0, r: -2 },
];

function fitsInsideFrame(bounds) {
  return (
    bounds.left >= 0 &&
    bounds.top >= 0 &&
    bounds.left + bounds.width <= HIVE_PREVIEW_FRAME.width &&
    bounds.top + bounds.height <= HIVE_PREVIEW_FRAME.height
  );
}

test("ring-1 hexes fit inside the preview frame", () => {
  for (const pos of RING1) {
    const b = getHiveHexBounds(pos);
    assert.ok(fitsInsideFrame(b), `ring1 ${pos.q},${pos.r} (${b.left}, ${b.top}) out of frame`);
  }
});

test("ring-2 hexes fit inside the preview frame", () => {
  for (const pos of RING2) {
    const b = getHiveHexBounds(pos);
    assert.ok(fitsInsideFrame(b), `ring2 ${pos.q},${pos.r} (${b.left}, ${b.top}) out of frame`);
  }
});

test("ring-1 and ring-2 hexes are all within frame (combined)", () => {
  const all = [...RING1, ...RING2];
  for (const pos of all) {
    const b = getHiveHexBounds(pos);
    assert.ok(fitsInsideFrame(b), `${pos.q},${pos.r} out of frame`);
  }
});

test("center hex (agent) is at a predictable size", () => {
  assert.strictEqual(HIVE_HEX_SIZE.width, 48);
  assert.strictEqual(HIVE_HEX_SIZE.height, 55);
});
