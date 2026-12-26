import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { HELPER_PLACES, helperPlaceContext } from "../docsLinks.js";
import { buildHelperPlaceValues } from "./context.js";

const questions = JSON.parse(readFileSync(new URL("../../../../hack/ask-helper-questions.json", import.meta.url), "utf8"));

test("every helper place has at least two release-testing questions", () => {
  for (const place of Object.keys(HELPER_PLACES)) assert.ok(questions.filter((q) => q.place === place).length >= 2, place);
});

test("release-testing questions use values their place sends", () => {
  for (const { place, question, values, points } of questions) {
    const built = buildHelperPlaceValues(place, values);
    for (const key of Object.keys(values).filter((name) => values[name] !== "")) assert.ok(key in built, `${place}: ${key}`);
    assert.ok(helperPlaceContext(place, built).length > 0);
    assert.ok(question && points.length > 0, `${place}: ${question}`);
    for (const { match } of points) new RegExp(match, "i");
  }
});
