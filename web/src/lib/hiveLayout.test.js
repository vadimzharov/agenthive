import test from "node:test";
import assert from "node:assert/strict";
import { computeHiveLayout, computeClusterFootprint, HEX_W, HEX_H } from "./hiveLayout.js";

function fixture(n) {
  return Array.from({ length: n }, (_, i) => ({
    id: `agent-${String(i).padStart(2, "0")}`,
    name: `agent-${String(i).padStart(2, "0")}${i % 11 === 0 ? "-with-a-long-readable-name" : ""}`,
    parentId: i > 0 && i % 4 === 0 ? `agent-${String(i - 1).padStart(2, "0")}` : "",
    itemCount: [0, 1, 2, 6, 7, 10, 14, 19][i % 8],
    labelText: `agent-${String(i).padStart(2, "0")}${i % 11 === 0 ? "-with-a-long-readable-name" : ""} · Provisioning`,
  }));
}

function overlapsHexes(a, b, pa, pb, scale) {
  for (const x of a.hexes) for (const y of b.hexes) {
    const dx = pb.x - pa.x + (y.x - x.x) * scale;
    const dy = pb.y - pa.y + (y.y - x.y) * scale;
    // Vertices of the same pointy-top hex used by the CSS clip path.
    const vertices = (cx, cy) => [[cx, cy - HEX_H * scale / 2], [cx + HEX_W * scale / 2, cy - HEX_H * scale / 4], [cx + HEX_W * scale / 2, cy + HEX_H * scale / 4], [cx, cy + HEX_H * scale / 2], [cx - HEX_W * scale / 2, cy + HEX_H * scale / 4], [cx - HEX_W * scale / 2, cy - HEX_H * scale / 4]];
    const av = vertices(0, 0), bv = vertices(dx, dy);
    const axes = [[1, 0], [0.5, Math.sqrt(3) / 2], [0.5, -Math.sqrt(3) / 2]];
    const intersects = axes.every(([ux, uy]) => {
      const project = pts => pts.map(([x1, y1]) => x1 * ux + y1 * uy);
      const aa = project(av), bb = project(bv);
      return Math.max(...aa) + 8 >= Math.min(...bb) && Math.max(...bb) + 8 >= Math.min(...aa);
    });
    if (intersects) return true;
  }
  return false;
}

test("Hive clusters and full-name labels do not overlap for supported crowds and viewports", () => {
  for (const [width, height] of [[900, 560], [1440, 800], [2200, 1200]]) {
    for (let n = 1; n <= 40; n++) {
      const agents = fixture(n);
      const layout = computeHiveLayout(agents, width, height);
      assert.ok(layout.scale >= 0.6);
      for (let i = 0; i < n; i++) for (let j = i + 1; j < n; j++) {
        const a = agents[i], b = agents[j];
        assert.equal(overlapsHexes(computeClusterFootprint(a.itemCount, a.labelText), computeClusterFootprint(b.itemCount, b.labelText), layout.positions.get(a.id), layout.positions.get(b.id), layout.scale), false, `${n} agents at ${width}x${height}: ${a.id}/${b.id}`);
        const ga = layout.footprints.get(a.id), gb = layout.footprints.get(b.id);
        const pa = layout.positions.get(a.id), pb = layout.positions.get(b.id);
        const labelA = { x: pa.x, y: pa.y + ga.labelY * layout.scale + ga.labelH / 2, w: ga.labelW, h: ga.labelH };
        const labelB = { x: pb.x, y: pb.y + gb.labelY * layout.scale + gb.labelH / 2, w: gb.labelW, h: gb.labelH };
        const rectsOverlap = (x, y, w, h, other) => Math.abs(x - other.x) < (w + other.w) / 2 && Math.abs(y - other.y) < (h + other.h) / 2;
        assert.equal(rectsOverlap(labelA.x, labelA.y, labelA.w, labelA.h, labelB), false, "label boxes overlap");
        for (const hex of gb.hexes) assert.equal(rectsOverlap(labelA.x, labelA.y, labelA.w, labelA.h, { x: pb.x + hex.x * layout.scale, y: pb.y + hex.y * layout.scale, w: HEX_W * layout.scale, h: HEX_H * layout.scale }), false, `label ${a.id} overlaps hex ${b.id}`);
        for (const hex of ga.hexes) assert.equal(rectsOverlap(labelB.x, labelB.y, labelB.w, labelB.h, { x: pa.x + hex.x * layout.scale, y: pa.y + hex.y * layout.scale, w: HEX_W * layout.scale, h: HEX_H * layout.scale }), false, `label ${b.id} overlaps hex ${a.id}`);
      }
    }
  }
});

test("layout is stable across repeated calls and shuffled input", () => {
  const agents = fixture(40);
  const a = computeHiveLayout(agents, 1440, 800);
  const b = computeHiveLayout(agents.slice().reverse(), 1440, 800);
  assert.deepEqual([...a.positions].sort(), [...b.positions].sort());
});

test("task agents start near their parent when space permits", () => {
  const agents = fixture(6);
  agents[4].parentId = agents[3].id;
  const { positions } = computeHiveLayout(agents, 1440, 800);
  const p = positions.get(agents[3].id), c = positions.get(agents[4].id);
  assert.ok(Math.hypot(p.x - c.x, p.y - c.y) < 500);
});

test("depth-first task families and cycles all receive distinct positions", () => {
  const agents = [
    { id: "root", name: "root", parentId: "", itemCount: 0, labelText: "root · Running" },
    { id: "child", name: "child", parentId: "root", itemCount: 19, labelText: "child · Provisioning" },
    { id: "grandchild", name: "grandchild", parentId: "child", itemCount: 2, labelText: "grandchild · Running" },
    { id: "cycle-a", name: "cycle-a", parentId: "cycle-b", itemCount: 7, labelText: "cycle-a · Running" },
    { id: "cycle-b", name: "cycle-b", parentId: "cycle-a", itemCount: 1, labelText: "cycle-b · Running" },
  ];
  const { positions, scale } = computeHiveLayout(agents, 1440, 800);
  assert.equal(positions.size, agents.length);
  assert.equal(computeClusterFootprint(0, "bare hub · Running").hexes.length, 1);
  assert.equal(computeClusterFootprint(19, "overflow · Running").hexes.length, 19);
  assert.deepEqual(computeClusterFootprint(19, "overflow · Running").hexes, computeClusterFootprint(18, "overflow · Running").hexes);
  for (let i = 0; i < agents.length; i++) for (let j = i + 1; j < agents.length; j++) {
    const a = agents[i], b = agents[j];
    assert.equal(overlapsHexes(computeClusterFootprint(a.itemCount, a.labelText), computeClusterFootprint(b.itemCount, b.labelText), positions.get(a.id), positions.get(b.id), scale), false, `${a.id}/${b.id}`);
  }
});

test("crowded layouts grow beyond the viewport", () => {
  const layout = computeHiveLayout(fixture(40), 900, 560);
  assert.ok(layout.scale >= 0.6);
  assert.ok(layout.contentW > 900 || layout.contentH > 560);
});
