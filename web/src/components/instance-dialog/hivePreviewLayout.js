export const HIVE_PREVIEW_FRAME = { width: 240, height: 220 };
export const HIVE_HEX_SIZE = { width: 48, height: 55 };

export function getHiveHexBounds({ q, r }) {
  const { width: frameWidth, height: frameHeight } = HIVE_PREVIEW_FRAME;
  const { width, height } = HIVE_HEX_SIZE;
  return {
    left: frameWidth / 2 + width * (q + r / 2) - width / 2,
    top: frameHeight / 2 + 0.75 * height * r - height / 2,
    width,
    height,
  };
}
