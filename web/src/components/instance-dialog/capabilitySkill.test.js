import { test } from "node:test";
import assert from "node:assert/strict";
import { loadCapabilitySkill } from "./capabilitySkill.js";

const counting = (responses) => {
  const calls = [];
  const fetcher = (id) => {
    calls.push(id);
    const r = responses[calls.length - 1];
    return r instanceof Error ? Promise.reject(r) : Promise.resolve(r);
  };
  return { fetcher, calls };
};

test("a loaded skill is cached: two loads fetch once", async () => {
  const cache = new Map();
  const { fetcher, calls } = counting([{ skill: { name: "browser", content: "# Browser" } }]);
  const a = await loadCapabilitySkill("browser", cache, fetcher);
  const b = await loadCapabilitySkill("browser", cache, fetcher);
  assert.deepEqual(a, { name: "browser", body: "# Browser", error: "" });
  assert.deepEqual(b, a);
  assert.deepEqual(calls, ["browser"]);
});

test("concurrent loads share one request", async () => {
  const cache = new Map();
  const { fetcher, calls } = counting([{ skill: { name: "buildkitd", content: "k" } }]);
  const [a, b] = await Promise.all([loadCapabilitySkill("buildkit", cache, fetcher), loadCapabilitySkill("buildkit", cache, fetcher)]);
  assert.equal(a.body, "k");
  assert.equal(b.body, "k");
  assert.equal(calls.length, 1);
});

test("empty or missing content is shown as an error", async () => {
  const { fetcher } = counting([{ skill: { name: "x", content: "" } }, { displayName: "No skill" }]);
  assert.equal((await loadCapabilitySkill("x", new Map(), fetcher)).error, "This capability's skill has no content.");
  assert.equal((await loadCapabilitySkill("y", new Map(), fetcher)).error, "This capability's skill has no content.");
});

test("a failure is not cached, so the next load retries", async () => {
  const cache = new Map();
  const { fetcher, calls } = counting([new Error("HTTP 500"), { skill: { name: "browser", content: "# ok" } }]);
  const first = await loadCapabilitySkill("browser", cache, fetcher);
  assert.equal(first.error, "Couldn't load the skill: HTTP 500");
  assert.equal(cache.has("browser"), false);
  const second = await loadCapabilitySkill("browser", cache, fetcher);
  assert.equal(second.body, "# ok");
  assert.equal(calls.length, 2);
});

test("a fetcher that throws synchronously is a failure, not a crash", async () => {
  const r = await loadCapabilitySkill("z", new Map(), () => { throw new Error("boom"); });
  assert.equal(r.error, "Couldn't load the skill: boom");
});
