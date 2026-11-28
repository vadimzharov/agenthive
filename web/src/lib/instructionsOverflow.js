// instructionsOverflow determines whether task instructions would overflow
// a two-line clamp. It compares the content's scrollHeight against the
// height of two lines of text plus the vertical padding of the container.
// This avoids the bug where an expanded element (no clamp applied) reports
// scrollHeight === clientHeight even though the content would overflow
// when collapsed.
//
// Parameters:
//   scrollHeight  – el.scrollHeight (full content height)
//   lineHeight    – parsed numeric lineHeight in px (from getComputedStyle)
//   paddingTop    – parsed numeric paddingTop in px
//   paddingBottom – parsed numeric paddingBottom in px
//
// Returns true when the content is taller than two lines + padding.
export function instructionsOverflow(
	scrollHeight,
	lineHeight,
	paddingTop,
	paddingBottom,
) {
	const clampedHeight = 2 * lineHeight + paddingTop + paddingBottom;
	return scrollHeight > clampedHeight;
}
