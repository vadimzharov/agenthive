export const HIVE_PREVIEW_FRAME = { width: 240, height: 220 };
export const HIVE_HEX_SIZE = { width: 48, height: 55 };

// The mockup's size (docs/design/245, 01-agent.png): used while the hive
// fits in one ring (up to 6 items) around the agent.
export const HIVE_PREVIEW_FRAME_LARGE = { width: 328, height: 290 };
export const HIVE_HEX_SIZE_LARGE = { width: 78, height: 90 };

// The frame and hex size for a hive of itemCount items: large for one ring,
// the compact size once a second ring is needed.
export function hiveLayoutFor(itemCount) {
  return itemCount <= 6
    ? { frame: HIVE_PREVIEW_FRAME_LARGE, hex: HIVE_HEX_SIZE_LARGE }
    : { frame: HIVE_PREVIEW_FRAME, hex: HIVE_HEX_SIZE };
}

export function getHiveHexBounds(pos) {
  return getHiveHexBoundsIn({ frame: HIVE_PREVIEW_FRAME, hex: HIVE_HEX_SIZE }, pos);
}

// Bounds of the hex at axial position pos within a layout ({frame, hex}).
export function getHiveHexBoundsIn({ frame, hex }, { q, r }) {
  const { width: frameWidth, height: frameHeight } = frame;
  const { width, height } = hex;
  return {
    left: frameWidth / 2 + width * (q + r / 2) - width / 2,
    top: frameHeight / 2 + 0.75 * height * r - height / 2,
    width,
    height,
  };
}
