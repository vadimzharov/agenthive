import test from "node:test";
import assert from "node:assert/strict";
import { filterAgents, readTagState, tagCounts, writeTagState } from "./tagFilter.js";
import { groupInstances } from "./agenthiveAccess.js";

const agent = (id, { parentId, tags = [], systemTags = [], phase = "Running", name = id } = {}) => ({
  spec: { id, name, parentId, tags },
  systemTags,
  phase,
});

test("filters OR tags while query and Running narrow the results", () => {
  const agents = [
    agent("one", { tags: ["team:one"], name: "Payments API" }),
    agent("two", { systemTags: ["cap:browser"], name: "Payments UI" }),
    agent("three", { tags: ["team:one"], name: "Payments old", phase: "Succeeded" }),
  ];
  assert.deepEqual(
    filterAgents(agents, { tags: ["team:one", "cap:browser"], query: "payments", runningOnly: true }).map((item) => item.spec.id),
    ["one", "two"],
  );
});

test("a child-only match groups as a visible orphan", () => {
  const visible = filterAgents([
    agent("parent"),
    agent("child", { parentId: "parent", tags: ["selected"] }),
  ], { tags: ["selected"] });
  assert.deepEqual(groupInstances(visible).map(({ instance, orphan }) => [instance.spec.id, orphan]), [["child", true]]);
});

test("counts count each tag once per visible agent", () => {
  assert.deepEqual(tagCounts([
    agent("a", { tags: ["same", "same"], systemTags: ["cap:x"] }),
    agent("b", { tags: ["same"] }),
  ]), [["cap:x", 1], ["same", 2]]);
});

test("URL tags and query take precedence over local storage", () => {
  assert.deepEqual(readTagState("?tag=team%3Aone&tag=cap%3Ax&q=pay", '{"tags":["local"],"query":""}'), {
    tags: ["team:one", "cap:x"], query: "pay",
  });
  assert.deepEqual(readTagState("", '{"tags":["local"],"query":"old"}'), { tags: ["local"], query: "old" });
});

test("writeTagState preserves unrelated query parameters while replacing tag state", () => {
  assert.equal(writeTagState("?view=hive&tag=old", { tags: ["parent:abc", "team:one"], query: "pay" }), "view=hive&tag=parent%3Aabc&tag=team%3Aone&q=pay");
});
