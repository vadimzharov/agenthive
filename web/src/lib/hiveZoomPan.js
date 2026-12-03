// Pure math for Hive view zoom and pan (issue #450).
// No React dependencies — usable from tests and components.

// Zoom range
export const MIN_ZOOM = 0.3;
export const MAX_ZOOM = 4;
export const DRAG_THRESHOLD = 5;

// Exponential zoom sensitivity: a single mouse-wheel notch (±100 lines × 16 = ±1600)
// gives ≈ ×1.4 zoom factor (the same as a one-finger trackpad pinch step).
const ZOOM_K = 0.0006;

/**
 * Normalize `deltaY` and `deltaMode` from a WheelEvent into a single
 * pixel-equivalent value, then return the zoom result.
 *
 * deltaMode 0 = pixels  (rare, used as-is)
 * deltaMode 1 = lines   (×16, the browser convention)
 * deltaMode 2 = pages   (×containerHeight)
 *
 * Returns `{ isZoom: true, delta }` when `ctrlKey`/`metaKey` is set,
 * or `{ isZoom: false }` otherwise (plain scroll, let the page handle it).
 */
export function zoomDeltaFromWheel({ deltaY, deltaMode, ctrlKey, metaKey }, containerHeight = 600) {
  if (!ctrlKey && !metaKey) return { isZoom: false };

  let normalized = deltaY;
  if (deltaMode === 1) normalized *= 16;
  else if (deltaMode === 2) normalized *= containerHeight;

  return { isZoom: true, delta: -normalized * ZOOM_K };
}

/**
 * Exponential zoom: `newZoom = currentZoom * Math.exp(delta)`.
 * The sign of `delta` is already inverted by `zoomDeltaFromWheel`, so
 * a negative wheel scroll (zoom-in gesture) gives a positive exponent.
 */
export function exponentialZoom(currentZoom, delta) {
  return currentZoom * Math.exp(delta);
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
export function clampPan({ x, y, zoom, contentW, contentH, containerW, containerH }) {
  const tw = contentW * zoom;
  const th = contentH * zoom;
  const maxX = Math.max(0, tw - containerW);
  const maxY = Math.max(0, th - containerH);
  return {
    x: clamp(x, containerW - tw, 0),
    y: clamp(y, containerH - th, 0),
  };
}

function clamp(v, min, max) {
  return Math.max(min, Math.min(max, v));
}
