import test from "node:test";
import strict from "node:assert";

/* Inline copy of the helper for testing. */
function countAgentsWithToolboxImage(image, images, instances) {
  const ref = `${image.repository}:${image.tag}`;
  let count = 0;
  for (const inst of instances) {
    const spec = inst?.spec || {};
    const repo = spec.toolsImageRepository || "";
    const tag = spec.toolsImageTag || "";
    const instRef = (repo && tag) ? `${repo}:${tag}` : "";
    if (instRef === ref) {
      count++;
    } else if (!instRef && image.isDefault) {
      count++;
    }
  }
  return count;
}

test("countAgentsWithToolboxImage — exact match", () => {
  const images = [{ repository: "ghcr.io/tools", tag: "v1", isDefault: false }];
  const instances = [
    { spec: { toolsImageRepository: "ghcr.io/tools", toolsImageTag: "v1" } },
    { spec: { toolsImageRepository: "ghcr.io/tools", toolsImageTag: "v1" } },
  ];
  strict.equal(countAgentsWithToolboxImage(images[0], images, instances), 2);
});

test("countAgentsWithToolboxImage — no match", () => {
  const images = [{ repository: "ghcr.io/tools", tag: "v1", isDefault: false }];
  const instances = [
    { spec: { toolsImageRepository: "other/tools", toolsImageTag: "v2" } },
  ];
  strict.equal(countAgentsWithToolboxImage(images[0], images, instances), 0);
});

test("countAgentsWithToolboxImage — no explicit image counts for default", () => {
  const images = [{ repository: "ghcr.io/tools", tag: "v1", isDefault: true }];
  const instances = [
    { spec: {} }, // no explicit image
    { spec: { toolsImageRepository: "", toolsImageTag: "" } }, // empty = default
    { spec: { toolsImageRepository: "other", toolsImageTag: "v2" } }, // explicit non-default
  ];
  strict.equal(countAgentsWithToolboxImage(images[0], images, instances), 2);
});

test("countAgentsWithToolboxImage — non-default row does not count empty instances", () => {
  const images = [{ repository: "other/tools", tag: "v2", isDefault: false }];
  const instances = [{ spec: {} }];
  strict.equal(countAgentsWithToolboxImage(images[0], images, instances), 0);
});

test("countAgentsWithToolboxImage — empty instances list", () => {
  const images = [{ repository: "ghcr.io/tools", tag: "v1", isDefault: true }];
  strict.equal(countAgentsWithToolboxImage(images[0], images, []), 0);
});
