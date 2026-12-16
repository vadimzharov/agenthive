import { describe, it } from "node:test";
import assert from "node:assert";
import {
  MIN_ZOOM,
  MAX_ZOOM,
  DRAG_THRESHOLD,
  classifyWheelEvent,
  NOTCH_ZOOM_FACTOR,
  exponentialZoom,
  wheelZoomTarget,
  wheelPanTarget,
  wheelPanConsumes,
  zoomTowardCursor,
  clampPan,
  centeredView,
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

describe("classifyWheelEvent", () => {
  it("zooms for line-mode mouse wheel notches", () => {
    assert.equal(classifyWheelEvent({ deltaY: -3, deltaMode: 1 }).kind, "zoom");
  });

  for (const deltaY of [-100, 100, -120, 120]) {
    it(`zooms for pixel-mode mouse notch ${deltaY}`, () => {
      const result = classifyWheelEvent({ deltaY, deltaX: 0, deltaMode: 0 });
      assert.equal(result.kind, "zoom");
      assert.equal(Math.sign(result.delta), -Math.sign(deltaY));
    });
  }

  it("zooms for Ctrl/Cmd wheel and trackpad pinch", () => {
    assert.equal(classifyWheelEvent({ deltaY: -0.5, deltaMode: 0, ctrlKey: true }).kind, "zoom");
    assert.equal(classifyWheelEvent({ deltaY: -0.5, deltaMode: 0, metaKey: true }).kind, "zoom");
  });

  it("pans for small and fractional pixel-mode trackpad swipes", () => {
    assert.deepEqual(classifyWheelEvent({ deltaY: 4, deltaX: 0, deltaMode: 0 }), { kind: "pan", dx: 0, dy: -4 });
    assert.deepEqual(classifyWheelEvent({ deltaY: 0.5, deltaX: -1.25, deltaMode: 0 }), { kind: "pan", dx: 1.25, dy: -0.5 });
  });

  it("zooms one fixed step per mouse notch, whatever its reported size", () => {
    for (const ev of [{ deltaY: -3, deltaMode: 1 }, { deltaY: -1, deltaMode: 2 }, { deltaY: -40, deltaX: 0, deltaMode: 0 }, { deltaY: -100, deltaX: 0, deltaMode: 0 }, { deltaY: -120, deltaX: 0, deltaMode: 0, ctrlKey: true }]) {
      const result = classifyWheelEvent(ev);
      assert.equal(result.kind, "zoom");
      assert.ok(Math.abs(Math.exp(result.delta) - NOTCH_ZOOM_FACTOR) < 1e-9, `step for ${JSON.stringify(ev)}`);
    }
    assert.ok(Math.abs(Math.exp(classifyWheelEvent({ deltaY: 100, deltaX: 0, deltaMode: 0 }).delta) - 1 / NOTCH_ZOOM_FACTOR) < 1e-9);
  });

  it("keeps trackpad pinch continuous", () => {
    const small = classifyWheelEvent({ deltaY: -2.5, deltaMode: 0, ctrlKey: true });
    const large = classifyWheelEvent({ deltaY: -10.5, deltaMode: 0, ctrlKey: true });
    assert.ok(small.delta > 0 && large.delta > small.delta);
  });

  it("normalizes line and page zoom deltas", () => {
    assert.ok(classifyWheelEvent({ deltaY: -1, deltaMode: 1 }).delta > 0);
    assert.ok(classifyWheelEvent({ deltaY: -1, deltaMode: 2 }, 600).delta > 0);
  });

  it("leaves zooming at either limit to the page", () => {
    assert.equal(wheelZoomTarget(MIN_ZOOM, -1), MIN_ZOOM);
    assert.equal(wheelZoomTarget(MAX_ZOOM, 1), MAX_ZOOM);
  });

  it("leaves a pan event to the page when the pan is clamped", () => {
    const view = { x: 0, y: 0, zoom: 1 };
    const dimensions = { contentW: 1600, contentH: 600, containerW: 800, containerH: 600 };
    const target = wheelPanTarget(view, { dx: 0, dy: 10 }, dimensions);
    assert.deepEqual(target, { x: 0, y: 0 });
    assert.deepEqual(wheelPanTarget(view, { dx: 0, dy: 10 }, dimensions), { x: 0, y: 0 });
    assert.equal(wheelPanConsumes(view, target, { dx: 0, dy: 10 }), false);
  });

  it("lets a clamped axis scroll the page while panning on the other axis", () => {
    const view = { x: 0, y: 0, zoom: 1 };
    const dimensions = { contentW: 1600, contentH: 600, containerW: 800, containerH: 600 };
    const target = wheelPanTarget(view, { dx: -5, dy: 10 }, dimensions);
    assert.deepEqual(target, { x: -5, y: 0 });
    assert.equal(wheelPanConsumes(view, target, { dx: -5, dy: 10 }), false);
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

it("centeredView puts the middle of grown content in the middle of the map", () => {
  assert.deepEqual(centeredView({ zoom: 1, contentW: 1856, contentH: 1166, containerW: 1136, containerH: 630 }), { zoom: 1, x: -360, y: -268 });
  assert.deepEqual(centeredView({ zoom: 0.5, contentW: 1000, contentH: 600, containerW: 1000, containerH: 600 }), { zoom: 0.5, x: 250, y: 150 });
});
