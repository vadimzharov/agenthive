import test from "node:test";
import assert from "node:assert/strict";
import { filterAgents, readTagState, tagCounts, writeTagState, tagGroups } from "./tagFilter.js";
import { groupInstances } from "./agenthiveAccess.js";

const agent = (id, { parentId, tags = [], systemTags = [], phase = "Running", name = id } = {}) => ({
  spec: { id, name, parentId, tags },
  systemTags,
  phase,
});

test("Not deployed filter narrows alongside tags, query, and Running", () => {
  const agents = [
    agent("not-deployed", { phase: "NotDeployed", tags: ["team:one"], name: "Payments" }),
    agent("running", { phase: "Running", tags: ["team:one"], name: "Payments" }),
    agent("other-team", { phase: "NotDeployed", tags: ["team:two"], name: "Payments" }),
  ];
  assert.deepEqual(filterAgents(agents, { tags: ["team:one"], query: "pay", notDeployedOnly: true }).map((item) => item.spec.id), ["not-deployed"]);
  assert.deepEqual(filterAgents(agents, { notDeployedOnly: true, runningOnly: true }), []);
});

test("filters AND across tag groups while query and Running narrow results", () => {
  const agents = [
    agent("one", { tags: ["team:one", "cap:browser"], name: "Payments API" }),
    agent("two", { systemTags: ["cap:browser"], name: "Payments UI" }),
    agent("three", { tags: ["team:one"], name: "Payments old", phase: "Succeeded" }),
  ];
  // team:one (other group) AND cap:browser (cap group) => only "one"
  assert.deepEqual(
    filterAgents(agents, { tags: ["team:one", "cap:browser"], query: "payments", runningOnly: true }).map((item) => item.spec.id),
    ["one"],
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

// --- New tests for grouped matching ---

test("single tag matches agents with that tag", () => {
  const agents = [
    agent("a", { systemTags: ["cap:browser", "type:opencode"] }),
    agent("b", { systemTags: ["type:claude"] }),
  ];
  assert.deepEqual(
    filterAgents(agents, { tags: ["cap:browser"] }).map((i) => i.spec.id),
    ["a"],
  );
});

test("two tags in same group match ANY (OR)", () => {
  const agents = [
    agent("a", { systemTags: ["cap:browser", "type:opencode"] }),
    agent("b", { systemTags: ["cap:terminal", "type:opencode"] }),
    agent("c", { systemTags: ["type:claude"] }),
  ];
  assert.deepEqual(
    filterAgents(agents, { tags: ["cap:browser", "cap:terminal"] }).map((i) => i.spec.id),
    ["a", "b"],
  );
});

test("tags in different groups match ALL (AND)", () => {
  const agents = [
    agent("a", { systemTags: ["cap:browser", "type:opencode"] }),
    agent("b", { systemTags: ["cap:browser", "type:claude"] }),
    agent("c", { systemTags: ["cap:terminal", "type:opencode"] }),
    agent("d", { systemTags: ["type:claude"] }),
  ];
  // cap:browser AND type:opencode => only agent "a"
  assert.deepEqual(
    filterAgents(agents, { tags: ["cap:browser", "type:opencode"] }).map((i) => i.spec.id),
    ["a"],
  );
});

test("owner tags and query combine with tag groups", () => {
  const agents = [
    agent("a", { tags: ["team:a"], systemTags: ["cap:browser", "type:opencode", "owner:user1"] }),
    agent("b", { tags: ["team:b"], systemTags: ["cap:browser", "type:opencode", "owner:user2"] }),
  ];
  assert.deepEqual(
    filterAgents(agents, { tags: ["cap:browser", "team:a"], query: "a" }).map((i) => i.spec.id),
    ["a"],
  );
});

test("query + runningOnly + tags all narrow", () => {
  const agents = [
    agent("a", { tags: ["team:a"], systemTags: ["cap:browser", "type:opencode"], name: "Alpha", phase: "Running" }),
    agent("b", { tags: ["team:a"], systemTags: ["cap:browser", "type:opencode"], name: "Alpha", phase: "Stopped" }),
    agent("c", { tags: ["team:b"], systemTags: ["cap:browser", "type:opencode"], name: "Beta", phase: "Running" }),
  ];
  assert.deepEqual(
    filterAgents(agents, { tags: ["cap:browser"], query: "alpha", runningOnly: true }).map((i) => i.spec.id),
    ["a"],
  );
});

test("parent: and mode: tags go in other group", () => {
  const agents = [
    agent("a", { systemTags: ["parent:parent1", "mode:task", "type:opencode"] }),
    agent("b", { systemTags: ["parent:parent2", "mode:persistent", "type:opencode"] }),
  ];
  // parent:parent1 (other) AND type:opencode (type) => both match
  assert.deepEqual(
    filterAgents(agents, { tags: ["parent:parent1", "type:opencode"] }).map((i) => i.spec.id),
    ["a"],
  );
});

test("tagGroups groups by prefix", () => {
  assert.deepEqual(
    tagGroups(["cap:browser", "cap:terminal", "type:opencode", "team:a", "mode:task"]),
    [["cap:browser", "cap:terminal"], ["type:opencode"], ["team:a", "mode:task"]],
  );
  assert.deepEqual(tagGroups([]), []);
  assert.deepEqual(tagGroups(["team:a"]), [["team:a"]]);
});
