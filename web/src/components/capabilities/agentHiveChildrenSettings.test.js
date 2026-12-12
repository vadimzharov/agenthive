import test from "node:test";
import assert from "node:assert/strict";
import { childrenSettingsPayload } from "./agentHiveChildrenSettings.js";

test("children setting defaults to any and emits canonical shape", () => {
	assert.deepEqual(childrenSettingsPayload({ maxChildren: 4 }), {
		maxChildren: 4,
		children: { source: "any", templates: [] },
	});
});

test("children setting retains selected template IDs", () => {
	assert.deepEqual(childrenSettingsPayload({ children: { source: "templates", templates: ["abc"] } }), {
		children: { source: "templates", templates: ["abc"] },
	});
});
