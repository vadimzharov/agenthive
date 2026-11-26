import { test } from "node:test";
import assert from "node:assert/strict";
import { getHiveHexBounds, getHiveHexBoundsIn, hiveLayoutFor, HIVE_PREVIEW_FRAME, HIVE_HEX_SIZE, HIVE_PREVIEW_FRAME_LARGE, HIVE_HEX_SIZE_LARGE } from "./hivePreviewLayout.js";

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

function hexPoints(bounds) {
  return [
    [bounds.left + bounds.width / 2, bounds.top],
    [bounds.left + bounds.width, bounds.top + bounds.height / 4],
    [bounds.left + bounds.width, bounds.top + bounds.height * 3 / 4],
    [bounds.left + bounds.width / 2, bounds.top + bounds.height],
    [bounds.left, bounds.top + bounds.height * 3 / 4],
    [bounds.left, bounds.top + bounds.height / 4],
  ];
}

function overlaps(first, second) {
  const polygons = [hexPoints(first), hexPoints(second)];
  for (const polygon of polygons) {
    for (let i = 0; i < polygon.length; i += 1) {
      const start = polygon[i];
      const end = polygon[(i + 1) % polygon.length];
      const axis = [-(end[1] - start[1]), end[0] - start[0]];
      const project = (point) => point[0] * axis[0] + point[1] * axis[1];
      const firstProjection = polygons[0].map(project);
      const secondProjection = polygons[1].map(project);
      if (Math.max(...firstProjection) <= Math.min(...secondProjection) + 1e-7 ||
        Math.max(...secondProjection) <= Math.min(...firstProjection) + 1e-7) return false;
    }
  }
  return true;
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

test("ring-1 hexes do not overlap each other", () => {
  const bounds = RING1.map(getHiveHexBounds);
  for (let i = 0; i < bounds.length; i += 1) {
    for (let j = i + 1; j < bounds.length; j += 1) {
      assert.ok(!overlaps(bounds[i], bounds[j]), `ring1 ${RING1[i].q},${RING1[i].r} overlaps ${RING1[j].q},${RING1[j].r}`);
    }
  }
});

test("ring-2 hexes do not overlap each other", () => {
  const bounds = RING2.map(getHiveHexBounds);
  for (let i = 0; i < bounds.length; i += 1) {
    for (let j = i + 1; j < bounds.length; j += 1) {
      assert.ok(!overlaps(bounds[i], bounds[j]), `ring2 ${RING2[i].q},${RING2[i].r} overlaps ${RING2[j].q},${RING2[j].r}`);
    }
  }
});

test("ring-1 and ring-2 hexes do not overlap each other", () => {
  const all = [...RING1, ...RING2];
  const bounds = all.map(getHiveHexBounds);
  for (let i = 0; i < bounds.length; i += 1) {
    for (let j = i + 1; j < bounds.length; j += 1) {
      assert.ok(!overlaps(bounds[i], bounds[j]), `${all[i].q},${all[i].r} overlaps ${all[j].q},${all[j].r}`);
    }
  }
});

test("center hex (0,0) does not overlap ring-1 hexes", () => {
  const center = getHiveHexBounds({ q: 0, r: 0 });
  for (const pos of RING1) {
    const b = getHiveHexBounds(pos);
    assert.ok(!overlaps(center, b), `center overlaps ring1 ${pos.q},${pos.r}`);
  }
});

test("large layout: ring-1 hexes fit the large frame and don't overlap", () => {
  const bounds = RING1.map((pos) => getHiveHexBoundsIn({ frame: HIVE_PREVIEW_FRAME_LARGE, hex: HIVE_HEX_SIZE_LARGE }, pos));
  for (const b of bounds) {
    assert.ok(b.left >= 0 && b.top >= 0 && b.left + b.width <= HIVE_PREVIEW_FRAME_LARGE.width && b.top + b.height <= HIVE_PREVIEW_FRAME_LARGE.height, `(${b.left}, ${b.top}) out of the large frame`);
  }
  for (let i = 0; i < bounds.length; i++) {
    for (let j = i + 1; j < bounds.length; j++) {
      const a = bounds[i], b = bounds[j];
      const dx = (a.left + a.width / 2) - (b.left + b.width / 2), dy = (a.top + a.height / 2) - (b.top + b.height / 2);
      assert.ok(Math.hypot(dx, dy) >= HIVE_HEX_SIZE_LARGE.width - 0.1, `hexes ${i} and ${j} overlap`);
    }
  }
});

test("hiveLayoutFor: large for one ring, compact once a second ring is needed", () => {
  assert.deepStrictEqual(hiveLayoutFor(0).hex, HIVE_HEX_SIZE_LARGE);
  assert.deepStrictEqual(hiveLayoutFor(6).hex, HIVE_HEX_SIZE_LARGE);
  assert.deepStrictEqual(hiveLayoutFor(7).hex, HIVE_HEX_SIZE);
  assert.deepStrictEqual(hiveLayoutFor(7).frame, HIVE_PREVIEW_FRAME);
});
