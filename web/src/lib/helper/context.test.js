import test from "node:test";
import assert from "node:assert/strict";
import { HELPER_PLACES, helperPlaceContext } from "../docsLinks.js";
import { buildHelperPlaceValues } from "./context.js";
import { helperQuestionPayload } from "./state.js";

test("every place builder sends only that place's defined fields", () => {
  for (const [placeID, place] of Object.entries(HELPER_PLACES)) {
    const source = Object.fromEntries(place.fields.map(({ key }, index) => [key, `MARKER_${placeID.replaceAll("/", "_")}_${index}`]));
    Object.assign(source, {
      password: "SECRET_PASSWORD_MARKER",
      gatewayURL: "SECRET_GATEWAY_MARKER",
      opencodeConfigJson: "SECRET_CONFIG_MARKER",
      customEnvironmentNames: "CUSTOM_ENV_NAME_MARKER",
      customEnvironmentValues: "CUSTOM_ENV_VALUE_MARKER",
      repositoryURL: "https://user:REPOSITORY_PASSWORD_MARKER@example.invalid/repo",
      bulkEnvironmentText: "BULK_ENVIRONMENT_MARKER",
      taskInstructions: "TASK_INSTRUCTIONS_MARKER",
    });
    const values = buildHelperPlaceValues(placeID, source);
    const fields = helperPlaceContext(placeID, values, {});
    const payload = helperQuestionPayload(placeID, place, "QUESTION_MARKER", fields);
    const expected = place.fields.filter(({ key }) => values[key]).map(({ label }) => label);
    assert.deepEqual(payload.fields.map(({ label }) => label), expected, `${placeID} sent unexpected fields`);
    const text = JSON.stringify(payload);
    for (const marker of ["SECRET_PASSWORD_MARKER", "SECRET_GATEWAY_MARKER", "SECRET_CONFIG_MARKER", "CUSTOM_ENV_NAME_MARKER", "CUSTOM_ENV_VALUE_MARKER", "REPOSITORY_PASSWORD_MARKER", "BULK_ENVIRONMENT_MARKER", "TASK_INSTRUCTIONS_MARKER"]) {
      assert.ok(!text.includes(marker), `${placeID} leaked ${marker}`);
    }
  }
});

test("opencode and environment validation messages use fixed text", () => {
  assert.equal(buildHelperPlaceValues("new-agent/agent", { errorKind: "opencode-json", message: "bad SECRET_KEY syntax" }).message, "opencode.json isn't valid JSON");
  assert.equal(buildHelperPlaceValues("credentials/form", { errorKind: "environment-line", message: "API_KEY=SECRET_VALUE" }).message, "An environment line isn't valid");
  assert.equal(buildHelperPlaceValues("credentials/form", { errorKind: "environment-line", message: "" }).message, undefined);
});
