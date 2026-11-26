import { describe, it } from "node:test";
import strict from "node:assert/strict";
import { loadCapabilitySkill } from "./capabilitySkill.js";

const fakeFetch = (responses) => {
  let i = 0;
  return () => {
    const r = responses[i++];
    if (r instanceof Error) return Promise.reject(r);
    return Promise.resolve(r);
  };
};

describe("loadCapabilitySkill", () => {
  it("caches successful fetch — fetcher called once for two loads", () => {
    const cache = new Map();
    const fetcher = fakeFetch([{ displayName: "Browser", skill: { content: "# Browser skill" } }]);

    const r1 = loadCapabilitySkill("browser", cache, fetcher);
    strict.equal(r1.loading, true);
    const r2 = loadCapabilitySkill("browser", cache, fetcher);
    strict.equal(r2, r1, "same loading object returned from cache");
  });

  it("resolves to body on success", async () => {
    const cache = new Map();
    const fetcher = fakeFetch([{ displayName: "Browser", skill: { content: "# Browser skill" } }]);

    const r = loadCapabilitySkill("browser", cache, fetcher);
    strict.equal(r.loading, true);
    const resolved = await r;
    strict.equal(resolved.name, "Browser");
    strict.equal(resolved.body, "# Browser skill");
    strict.equal(resolved.error, null);
  });

  it("maps empty content to error", async () => {
    const cache = new Map();
    const fetcher = fakeFetch([{ displayName: "EmptyCap", skill: { content: "" } }]);

    const r = loadCapabilitySkill("empty", cache, fetcher);
    const resolved = await r;
    strict.equal(resolved.error, "This capability's skill has no content.");
    strict.equal(resolved.body, null);
  });

  it("maps missing skill.content to error", async () => {
    const cache = new Map();
    const fetcher = fakeFetch([{ displayName: "NoSkill" }]);

    const r = loadCapabilitySkill("noskill", cache, fetcher);
    const resolved = await r;
    strict.equal(resolved.error, "This capability's skill has no content.");
  });

  it("failure is NOT cached — next call retries", async () => {
    const cache = new Map();
    const fetcher = fakeFetch([
      new Error("network error"),
      { displayName: "Recovered", skill: { content: "# recovered" } },
    ]);

    const r1 = loadCapabilitySkill("browser", cache, fetcher);
    const err = await r1;
    strict.ok(err.error.includes("Couldn't load the skill"));
    strict.equal(cache.size, 0, "cache is empty after failure");

    const r2 = loadCapabilitySkill("browser", cache, fetcher);
    const recovered = await r2;
    strict.equal(recovered.body, "# recovered");
  });

  it("second unique capability is not affected by first cache", () => {
    const cache = new Map();
    const fetcher = fakeFetch([
      { displayName: "Browser", skill: { content: "b" } },
      { displayName: "BuildKit", skill: { content: "k" } },
    ]);

    loadCapabilitySkill("browser", cache, fetcher);
    const r2 = loadCapabilitySkill("buildkit", cache, fetcher);
    strict.equal(r2.loading, true);
    strict.notEqual(r2, cache.get("browser"));
  });
});
