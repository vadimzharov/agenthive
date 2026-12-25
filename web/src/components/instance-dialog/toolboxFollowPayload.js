export function shouldSendToolboxFollowChoice({ forCreate, pinned, selectedImageId, followedImageId, templateMode = false }) {
  return !templateMode && !pinned && !!selectedImageId && (forCreate || selectedImageId !== (followedImageId || ""));
}

export function shouldShowToolboxFollowMode(templateMode) {
  return !templateMode;
}

export function toolboxFollowModeChanged({ templateMode, pinned, followedImageId }) {
  return !templateMode && pinned !== !followedImageId;
}
