import test from "node:test";
import assert from "node:assert/strict";
import { agentsWithToolboxImage, countAgentsWithToolboxImage, followersOfToolboxImage, missingToolboxImages, pinnedAgentsWithToolboxImage, toolboxOn } from "./toolboxUsage.js";

const std = { repository: "ghcr.io/tools", tag: "v1", isDefault: true };
const dev = { repository: "ghcr.io/tools-dev", tag: "v1", isDefault: false };
const withImage = (repo, tag, extra = {}) => ({ spec: { capabilities: { toolbox: {} }, toolsImageRepository: repo, toolsImageTag: tag, ...extra } });

test("an explicit image counts for its own row only", () => {
  const instances = [withImage("ghcr.io/tools-dev", "v1"), withImage("ghcr.io/tools-dev", "v1")];
  assert.equal(countAgentsWithToolboxImage(dev, instances), 2);
  assert.equal(countAgentsWithToolboxImage(std, instances), 0);
});

test("no image of its own counts for the default row", () => {
  const instances = [{ spec: { capabilities: { toolbox: {} } } }, withImage("", "")];
  assert.equal(countAgentsWithToolboxImage(std, instances), 2);
  assert.equal(countAgentsWithToolboxImage(dev, instances), 0);
});

test("a different tag of the same repository doesn't count", () => {
  assert.equal(countAgentsWithToolboxImage(std, [withImage("ghcr.io/tools", "v2")]), 0);
});

test("agents with the Toolbox off are not counted", () => {
  const instances = [
    { spec: { capabilities: { browser: {} } } },
    { spec: { toolsImageRepository: std.repository, toolsImageTag: std.tag } },
    { spec: { capabilities: { toolbox: { delivery: "copy" } } } },
  ];
  assert.equal(countAgentsWithToolboxImage(std, instances), 1);
});

test("toolboxOn follows the capabilities map; a missing map means off", () => {
  assert.equal(toolboxOn({ spec: { capabilities: { toolbox: {} } } }), true);
  assert.equal(toolboxOn({ spec: { capabilities: {} } }), false);
  assert.equal(toolboxOn({ spec: {} }), false);
});

test("matching agents are returned and missing catalog images are grouped", () => {
  const first = withImage("old/tools", "v1", { id: "a" });
  const second = withImage("old/tools", "v1", { id: "b" });
  const defaulted = withImage("", "", { id: "c" });
  const off = withImage("gone", "v9", { id: "d", capabilities: undefined });
  assert.deepEqual(agentsWithToolboxImage(std, [first, defaulted]).map((agent) => agent.spec.id), ["c"]);
  assert.deepEqual(missingToolboxImages([std], [first, second, defaulted, off]), [
    { reference: "old/tools:v1", agents: [first, second] },
  ]);
});

test("catalog moves separate pinned agents from followers", () => {
  const image = { id: "stable", repository: "tools", tag: "v1" };
  const pinned = { spec: { capabilities: { toolbox: {} }, toolsImageRepository: "tools", toolsImageTag: "v1" } };
  const followed = { spec: { capabilities: { toolbox: {} }, followedToolboxImageId: "stable", toolsImageRepository: "tools", toolsImageTag: "v1" } };
  assert.deepEqual(pinnedAgentsWithToolboxImage(image, [pinned, followed]), [pinned]);
  assert.deepEqual(followersOfToolboxImage(image, [pinned, followed]), [followed]);
});

test("a follower on an old catalog version stays in Used by, not Not in catalog", () => {
  const image = { id: "stable", repository: "tools", tag: "v2" };
  const follower = withImage("tools", "v1", { id: "follower", followedToolboxImageId: "stable" });
  assert.deepEqual(agentsWithToolboxImage(image, [follower]), [follower]);
  assert.equal(countAgentsWithToolboxImage(image, [follower]), 1);
  assert.deepEqual(missingToolboxImages([image], [follower]), []);
});
