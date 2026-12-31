import test from "node:test";
import assert from "node:assert/strict";
import { agentHome, isHomeEviction, isRecent, keptPaths } from "./keptPaths.js";

const claude = { paths: { config: "/home/claude/.claude", data: "/home/claude/.cache", uploads: "/home/claude/.cache/agenthive-uploads" } };

test("kept paths come from the definition, without a path inside another", () => {
  assert.deepEqual(keptPaths(claude, { agentType: "claude" }).kept, ["/workspace", "/home/claude/.claude", "/home/claude/.cache"]);
});

test("uploads outside the data path are listed", () => {
  const definition = { paths: { ...claude.paths, uploads: "/data/in" } };
  assert.ok(keptPaths(definition, { agentType: "claude" }).kept.includes("/data/in"));
});

test("folders to keep are listed with their full path", () => {
  const { kept } = keptPaths(claude, { agentType: "claude", keepHomeFolders: [".config", ".foo"] });
  assert.deepEqual(kept.slice(-2), ["/home/claude/.config", "/home/claude/.foo"]);
});

test("before the definitions have loaded, only the known paths are listed", () => {
  assert.deepEqual(keptPaths(null, { agentType: "pi", keepHomeFolders: [".foo"] }).kept, ["/workspace", "/home/pi/.foo"]);
});

test("the home folder is the one the instance chart uses", () => {
  assert.equal(agentHome("codex"), "/home/codex");
});

test("only the home folder's own limit gives the hint", () => {
  assert.equal(isHomeEviction({ reason: "evicted", message: "the home folder exceeded its 10Gi limit" }), true);
  assert.equal(isHomeEviction({ reason: "evicted", message: "the pod was evicted: The node was low on resource: memory." }), false);
  assert.equal(isHomeEviction({ reason: "exited", message: "the agent's process ended with exit code 1" }), false);
  assert.equal(isHomeEviction(undefined), false);
});

test("a restart is recent for an hour", () => {
  const now = Date.parse("2026-12-31T04:00:00Z");
  assert.equal(isRecent("2026-12-31T03:01:00Z", now), true);
  assert.equal(isRecent("2026-12-31T02:59:00Z", now), false);
  assert.equal(isRecent(undefined, now), false);
});
