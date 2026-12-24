import test from "node:test";
import assert from "node:assert/strict";
import { agentsWithToolboxImage, countAgentsWithToolboxImage, missingToolboxImages, toolboxOn } from "./toolboxUsage.js";

const std = { repository: "ghcr.io/tools", tag: "v1", isDefault: true };
const dev = { repository: "ghcr.io/tools-dev", tag: "v1", isDefault: false };
const withImage = (repo, tag, extra = {}) => ({ spec: { toolsImageRepository: repo, toolsImageTag: tag, ...extra } });

test("an explicit image counts for its own row only", () => {
  const instances = [withImage("ghcr.io/tools-dev", "v1"), withImage("ghcr.io/tools-dev", "v1")];
  assert.equal(countAgentsWithToolboxImage(dev, instances), 2);
  assert.equal(countAgentsWithToolboxImage(std, instances), 0);
});

test("no image of its own counts for the default row", () => {
  const instances = [{ spec: {} }, { spec: { toolsImageRepository: "", toolsImageTag: "" } }];
  assert.equal(countAgentsWithToolboxImage(std, instances), 2);
  assert.equal(countAgentsWithToolboxImage(dev, instances), 0);
});

test("a different tag of the same repository doesn't count", () => {
  assert.equal(countAgentsWithToolboxImage(std, [withImage("ghcr.io/tools", "v2")]), 0);
});

test("agents with the Toolbox off are not counted", () => {
  const instances = [
    { spec: { capabilities: { browser: {} } } },
    { spec: { toolboxDisabled: true } },
    { spec: { capabilities: { toolbox: { delivery: "copy" } } } },
  ];
  assert.equal(countAgentsWithToolboxImage(std, instances), 1);
});

test("toolboxOn follows the capabilities map, then the legacy flag", () => {
  assert.equal(toolboxOn({ spec: { capabilities: { toolbox: {} } } }), true);
  assert.equal(toolboxOn({ spec: { capabilities: {} } }), false);
  assert.equal(toolboxOn({ spec: {} }), true);
  assert.equal(toolboxOn({ spec: { toolboxDisabled: true } }), false);
});

test("matching agents are returned and missing catalog images are grouped", () => {
  const first = { spec: { id: "a", toolsImageRepository: "old/tools", toolsImageTag: "v1" } };
  const second = { spec: { id: "b", toolsImageRepository: "old/tools", toolsImageTag: "v1" } };
  const defaulted = { spec: { id: "c" } };
  const off = { spec: { id: "d", toolboxDisabled: true, toolsImageRepository: "gone", toolsImageTag: "v9" } };
  assert.deepEqual(agentsWithToolboxImage(std, [first, defaulted]).map((agent) => agent.spec.id), ["c"]);
  assert.deepEqual(missingToolboxImages([std], [first, second, defaulted, off]), [
    { reference: "old/tools:v1", agents: [first, second] },
  ]);
});
