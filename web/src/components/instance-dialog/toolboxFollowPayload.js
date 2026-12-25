export function shouldSendToolboxFollowChoice({ forCreate, pinned, selectedImageId, followedImageId }) {
  return !pinned && !!selectedImageId && (forCreate || selectedImageId !== (followedImageId || ""));
}

export function toolboxFollowModeChanged({ templateMode, pinned, followedImageId }) {
  return !templateMode && pinned !== !followedImageId;
}
