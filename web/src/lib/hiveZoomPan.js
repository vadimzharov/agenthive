// Pure math for Hive view zoom and pan (issue #450).
// No React dependencies — usable from tests and components.

// Zoom range
export const MIN_ZOOM = 0.3;
export const MAX_ZOOM = 4;
export const DRAG_THRESHOLD = 5;

// Exponential zoom sensitivity for continuous input (trackpad pinch, which
// browsers report as small pixel deltas with ctrlKey set).
const ZOOM_K = 0.0006;

// A mouse-wheel notch is a discrete step: each one zooms by a fixed factor,
// whatever delta size the browser and OS report for it (40, 53, 100, 120
// pixels, or 3 lines). Scaling notches by ZOOM_K made one notch only ~6%.
export const NOTCH_ZOOM_FACTOR = 1.2;
const NOTCH_DELTA = Math.log(NOTCH_ZOOM_FACTOR);

/**
 * Classify a WheelEvent as zoom, pan, or unhandled.
 *
 * deltaMode 0 = pixels  (rare, used as-is)
 * deltaMode 1 = lines   (×16, the browser convention)
 * deltaMode 2 = pages   (×containerHeight)
 *
 * Pixel-mode integer deltas of at least 40 are treated as mouse-wheel
 * notches (common values include 40, 53, 100, and 120); high-resolution
 * mice may be indistinguishable from trackpads and pan instead. No wheel
 * heuristic is perfect.
 */
export function classifyWheelEvent({ deltaX = 0, deltaY, deltaMode, ctrlKey, metaKey }, containerHeight = 600) {
  const pixelMouseNotch = deltaMode === 0 && deltaX === 0 && Math.abs(deltaY) >= 40 && Number.isInteger(deltaY);
  if (deltaMode === 1 || deltaMode === 2 || pixelMouseNotch) {
    // Mouse wheel, with or without Ctrl/Cmd: one fixed step per notch.
    return { kind: "zoom", delta: -Math.sign(deltaY) * NOTCH_DELTA };
  }
  if (ctrlKey || metaKey) {
    let normalized = deltaY;
    if (deltaMode === 1) normalized *= 16;
    else if (deltaMode === 2) normalized *= containerHeight;
    return { kind: "zoom", delta: -normalized * ZOOM_K };
  }

  if (deltaMode === 0) return { kind: "pan", dx: -deltaX, dy: -deltaY };
  return { kind: "none" };
}

/**
 * Exponential zoom: `newZoom = currentZoom * Math.exp(delta)`.
 * The sign of `delta` is already inverted by `classifyWheelEvent`, so
 * a negative wheel scroll (zoom-in gesture) gives a positive exponent.
 */
export function exponentialZoom(currentZoom, delta) {
  return currentZoom * Math.exp(delta);
}

/** Return the bounded zoom target for a wheel zoom event. */
export function wheelZoomTarget(currentZoom, delta) {
  return clamp(exponentialZoom(currentZoom, delta), MIN_ZOOM, MAX_ZOOM);
}

/** Return the bounded pan target for a wheel pan event. */
export function wheelPanTarget(view, { dx, dy }, dimensions) {
  return clampPan({ ...view, x: view.x + dx, y: view.y + dy, ...dimensions });
}

/** A clamped wheel axis belongs to page scrolling, even if the other pans. */
export function wheelPanConsumes(view, target, { dx, dy }) {
  return (dx === 0 || target.x !== view.x) && (dy === 0 || target.y !== view.y);
}

/**
 * Given oldZoom, newZoom, the current pan, and the cursor position
 * (relative to the container), compute the pan that keeps the point
 * under the cursor at the same screen position.
 *
 * Returns `{ x, y }` — the new pan values.
 */
export function zoomTowardCursor({ currentZoom, newZoom, x, y, cursorX, cursorY, containerW, containerH }) {
  // World coordinate under the cursor before the zoom:
  const worldX = (cursorX - x) / currentZoom;
  const worldY = (cursorY - y) / currentZoom;
  // Pan so that same world coordinate is still under the cursor:
  return {
    x: cursorX - worldX * newZoom,
    y: cursorY - worldY * newZoom,
  };
}

/**
 * Clamp `pan` so content never moves completely off-screen.
 * `contentW`/`contentH` are the transformed (zoomed) content dimensions.
 */
// centeredView returns the pan that puts the middle of the content in the
// middle of the container at the given zoom (#1042: the content can grow
// past the visible map, and the default view should show its centre).
export function centeredView({ zoom, contentW, contentH, containerW, containerH }) {
  return { zoom, x: (containerW - contentW * zoom) / 2, y: (containerH - contentH * zoom) / 2 };
}

export function clampPan({ x, y, zoom, contentW, contentH, containerW, containerH }) {
  const tw = contentW * zoom;
  const th = contentH * zoom;
  return {
    x: clamp(x, Math.min(0, containerW - tw), Math.max(0, containerW - tw)),
    y: clamp(y, Math.min(0, containerH - th), Math.max(0, containerH - th)),
  };
}

function clamp(v, min, max) {
  return Math.max(min, Math.min(max, v));
}
