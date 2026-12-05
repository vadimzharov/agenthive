export function visibleTagChips(tags = [], max) {
  const userTags = tags || [];
  const visible = max ? userTags.slice(0, max) : userTags;
  return { visible, hidden: userTags.slice(visible.length) };
}
