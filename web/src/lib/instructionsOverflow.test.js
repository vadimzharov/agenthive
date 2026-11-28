import test from "node:test";
import assert from "node:assert/strict";
import { instructionsOverflow } from "../lib/instructionsOverflow.js";

test("instructionsOverflow returns false when content fits in two lines", () => {
	// 1.5 line height, 8px top + 8px bottom padding.
	// Two lines = 30px, plus 16px padding = 46px clamped height.
	// Content of 40px fits.
	assert.equal(
		instructionsOverflow(40, 15, 8, 8),
		false,
		"content shorter than two lines + padding should not overflow",
	);
});

test("instructionsOverflow returns false when content exactly equals two lines + padding", () => {
	// Exactly two lines + padding.
	assert.equal(
		instructionsOverflow(46, 15, 8, 8),
		false,
		"content equal to two lines + padding should not overflow",
	);
});

test("instructionsOverflow returns true when content exceeds two lines", () => {
	// 47px > 46px clamped height.
	assert.equal(
		instructionsOverflow(47, 15, 8, 8),
		true,
		"content taller than two lines + padding should overflow",
	);
});

test("instructionsOverflow handles single-line content", () => {
	// One line of text should not overflow.
	assert.equal(
		instructionsOverflow(15, 15, 8, 8),
		false,
		"single line should not overflow",
	);
});

test("instructionsOverflow handles zero padding", () => {
	assert.equal(
		instructionsOverflow(31, 15, 0, 0),
		true,
		"three lines with no padding should overflow",
	);
	assert.equal(
		instructionsOverflow(30, 15, 0, 0),
		false,
		"two lines with no padding should not overflow",
	);
});

test("instructionsOverflow handles large lineHeight", () => {
	// 24px lineHeight, 4px padding each side.
	// Clamped = 2*24 + 8 = 56.
	assert.equal(
		instructionsOverflow(56, 24, 4, 4),
		false,
	);
	assert.equal(
		instructionsOverflow(57, 24, 4, 4),
		true,
	);
});
