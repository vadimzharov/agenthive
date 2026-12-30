import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { HELPER_PLACES, helperPlaceContext } from "../docsLinks.js";
import { buildHelperPlaceValues } from "./context.js";

const questions = JSON.parse(readFileSync(new URL("../../../../hack/ask-helper-questions.json", import.meta.url), "utf8"));

test("every helper place has at least two release-testing questions", () => {
  for (const place of Object.keys(HELPER_PLACES)) assert.ok(questions.filter((q) => q.place === place).length >= 2, place);
});

test("Chat setup release questions cover page, settings, capability routing, and unsupported conversations", () => {
  assert.ok(questions.filter((q) => q.place === "chat/page").length >= 4);
  assert.ok(questions.filter((q) => q.place === "settings/chat").length >= 3);
  const telegramSetup = questions.find((q) => /I want my agent to ask me on Telegram and wait for my answer/i.test(q.question));
  assert.equal(telegramSetup?.place, "new-agent/capabilities");
  // The answer must come from the helper, not from the question.
  assert.doesNotMatch(`${telegramSetup.question} ${telegramSetup.values.enabledCapabilities}`, /chat/i);
  assert.ok(questions.some((q) => q.place === "chat/page" && /Can I start a conversation with an agent/i.test(q.question)));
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

test("agent page release questions cover delivery, child access, both network modes, skills, and restore hold", () => {
  const pageQuestions = questions.filter((question) => question.place === "agent/page");
  assert.equal(pageQuestions.length, 8);
  assert.ok(pageQuestions.some(({ values, question }) => values.isChild === false && /child agents/i.test(question)));
  assert.ok(pageQuestions.some(({ values }) => values.isChild === true));
  assert.ok(pageQuestions.some(({ values }) => values.networkMode === "open"));
  assert.ok(pageQuestions.some(({ values }) => values.networkMode === "restricted"));
  assert.ok(pageQuestions.some(({ values }) => values.toolsDeliveryMode === "image-volume"));
  assert.ok(pageQuestions.some(({ values }) => values.toolsDeliveryMode === "copy"));
  assert.ok(pageQuestions.some(({ question }) => /skill/i.test(question)));
  assert.ok(pageQuestions.some(({ values }) => values.restoreOnHold === true && values.editAvailable === false));
});
