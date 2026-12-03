import { describe, it } from "node:test";
import assert from "node:assert";
import {
  MIN_ZOOM,
  MAX_ZOOM,
  DRAG_THRESHOLD,
  zoomDeltaFromWheel,
  exponentialZoom,
  zoomTowardCursor,
  clampPan,
} from "./hiveZoomPan.js";

describe("hiveZoomPan constants", () => {
  it("MIN_ZOOM is a positive number less than 1", () => {
    assert.ok(MIN_ZOOM > 0 && MIN_ZOOM < 1);
  });

  it("MAX_ZOOM is greater than 1", () => {
    assert.ok(MAX_ZOOM > 1);
  });

  it("DRAG_THRESHOLD is a positive number", () => {
    assert.ok(DRAG_THRESHOLD > 0);
  });
});

describe("zoomDeltaFromWheel", () => {
  it("returns { isZoom: true, delta } for ctrl+wheel", () => {
    const r = zoomDeltaFromWheel({ deltaY: -100, deltaMode: 1, ctrlKey: true, metaKey: false });
    assert.strictEqual(r.isZoom, true);
    assert.ok(typeof r.delta === "number");
  });

  it("returns { isZoom: true, delta } for meta+wheel", () => {
    const r = zoomDeltaFromWheel({ deltaY: -100, deltaMode: 1, ctrlKey: false, metaKey: true });
    assert.strictEqual(r.isZoom, true);
  });

  it("returns { isZoom: false } for plain wheel", () => {
    const r = zoomDeltaFromWheel({ deltaY: -100, deltaMode: 1, ctrlKey: false, metaKey: false });
    assert.strictEqual(r.isZoom, false);
  });

  it("normalizes lines (deltaMode=1) by ×16", () => {
    const r = zoomDeltaFromWheel({ deltaY: -1, deltaMode: 1, ctrlKey: true, metaKey: false });
    assert.ok(r.isZoom);
    assert.ok(r.delta > 0);
  });

  it("normalizes pages (deltaMode=2) by ×containerHeight", () => {
    const r = zoomDeltaFromWheel({ deltaY: -1, deltaMode: 2, ctrlKey: true, metaKey: false }, 600);
    assert.ok(r.isZoom);
    assert.ok(r.delta > 0);
  });

  it("negative deltaY (scroll up) gives positive delta (zoom in)", () => {
    const r = zoomDeltaFromWheel({ deltaY: -100, deltaMode: 1, ctrlKey: true, metaKey: false });
    assert.ok(r.delta > 0);
  });

  it("positive deltaY (scroll down) gives negative delta (zoom out)", () => {
    const r = zoomDeltaFromWheel({ deltaY: 100, deltaMode: 1, ctrlKey: true, metaKey: false });
    assert.ok(r.delta < 0);
  });
});

describe("exponentialZoom", () => {
  it("positive delta increases zoom", () => {
    const z = exponentialZoom(1, 0.3);
    assert.ok(z > 1);
  });

  it("negative delta decreases zoom", () => {
    const z = exponentialZoom(1, -0.3);
    assert.ok(z < 1);
  });

  it("zero delta keeps zoom the same", () => {
    assert.strictEqual(exponentialZoom(1.5, 0), 1.5);
  });
});

describe("zoomTowardCursor", () => {
  const containerW = 800;
  const containerH = 600;

  it("zooming in at center keeps center fixed", () => {
    const result = zoomTowardCursor({
      currentZoom: 1,
      newZoom: 2,
      x: 0,
      y: 0,
      cursorX: containerW / 2,
      cursorY: containerH / 2,
      containerW,
      containerH,
    });
    // World under cursor: (400/1, 300/1) = (400, 300)
    // New pan: 400 - 400*2 = -400, 300 - 300*2 = -300
    assert.strictEqual(result.x, -400);
    assert.strictEqual(result.y, -300);
  });

  it("zooming in at top-left corner shifts pan", () => {
    const result = zoomTowardCursor({
      currentZoom: 1,
      newZoom: 2,
      x: 0,
      y: 0,
      cursorX: 0,
      cursorY: 0,
      containerW,
      containerH,
    });
    // Cursor at (0,0), zooming in: pan should move so (0,0) stays at (0,0)
    assert.strictEqual(result.x, 0);
    assert.strictEqual(result.y, 0);
  });

  it("zooming in at offset cursor shifts pan proportionally", () => {
    const result = zoomTowardCursor({
      currentZoom: 1,
      newZoom: 2,
      x: 0,
      y: 0,
      cursorX: 200,
      cursorY: 150,
      containerW,
      containerH,
    });
    // World under cursor: (200, 150). After zoom: pan = cursor - world*newZoom
    assert.strictEqual(result.x, 200 - 200 * 2);
    assert.strictEqual(result.y, 150 - 150 * 2);
  });

  it("zooming out reverses the relationship", () => {
    const result = zoomTowardCursor({
      currentZoom: 2,
      newZoom: 1,
      x: -100,
      y: -50,
      cursorX: 400,
      cursorY: 300,
      containerW,
      containerH,
    });
    // World under cursor: ((400 - (-100)) / 2, (300 - (-50)) / 2) = (250, 175)
    // New pan: 400 - 250*1 = 150, 300 - 175*1 = 125
    assert.strictEqual(result.x, 150);
    assert.strictEqual(result.y, 125);
  });
});

describe("clampPan", () => {
  it("prevents panning content completely off-screen to the right", () => {
    const result = clampPan({
      x: 1000,
      y: 0,
      zoom: 1,
      contentW: 800,
      contentH: 600,
      containerW: 800,
      containerH: 600,
    });
    assert.strictEqual(result.x, 0);
  });

  it("prevents panning content completely off-screen to the left", () => {
    const result = clampPan({
      x: -1000,
      y: 0,
      zoom: 1,
      contentW: 800,
      contentH: 600,
      containerW: 800,
      containerH: 600,
    });
    assert.strictEqual(result.x, 0);
  });

  it("prevents panning content completely off-screen up", () => {
    const result = clampPan({
      x: 0,
      y: -1000,
      zoom: 1,
      contentW: 800,
      contentH: 600,
      containerW: 800,
      containerH: 600,
    });
    assert.strictEqual(result.y, 0);
  });

  it("prevents panning content completely off-screen down", () => {
    const result = clampPan({
      x: 0,
      y: 1000,
      zoom: 1,
      contentW: 800,
      contentH: 600,
      containerW: 800,
      containerH: 600,
    });
    assert.strictEqual(result.y, 0);
  });

  it("allows full pan when zoom > 1 and content is larger than container", () => {
    const cW = 800, cH = 600;
    const result = clampPan({
      x: 200,
      y: 100,
      zoom: 1.5,
      contentW: 800,
      contentH: 600,
      containerW: cW,
      containerH: cH,
    });
    // Content is 1200×900, container 800×600 → pan range: [-400, 0] (x), [-300, 0] (y)
    assert.ok(result.x >= cW - 800 * 1.5);
    assert.ok(result.x <= 0);
    assert.ok(result.y >= cH - 600 * 1.5);
    assert.ok(result.y <= 0);
  });

  it("allows no pan when zoom = 1 and content = container", () => {
    const result = clampPan({
      x: 50,
      y: 30,
      zoom: 1,
      contentW: 800,
      contentH: 600,
      containerW: 800,
      containerH: 600,
    });
    assert.strictEqual(result.x, 0);
    assert.strictEqual(result.y, 0);
  });

  it("allows pan when zoom < 1 and content is smaller than container", () => {
    const result = clampPan({
      x: 200,
      y: 150,
      zoom: 0.5,
      contentW: 800,
      contentH: 600,
      containerW: 800,
      containerH: 600,
    });
    // Content is 400x300, container 800x600 -> pan range: [0, 400] (x), [0, 300] (y)
    assert.strictEqual(result.x, 200);
    assert.strictEqual(result.y, 150);
  });

  it("clamps x below minimum when zoom < 1", () => {
    const result = clampPan({
      x: -500,
      y: 0,
      zoom: 0.5,
      contentW: 800,
      contentH: 600,
      containerW: 800,
      containerH: 600,
    });
    assert.strictEqual(result.x, 0);
  });

  it("clamps x above maximum when zoom < 1", () => {
    const result = clampPan({
      x: 500,
      y: 0,
      zoom: 0.5,
      contentW: 800,
      contentH: 600,
      containerW: 800,
      containerH: 600,
    });
    assert.strictEqual(result.x, 400);
  });
});
