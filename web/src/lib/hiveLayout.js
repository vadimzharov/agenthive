// Pure geometry for the Hive map. Positions are stable for a given agent set.
export const HEX_W = 110;
export const HEX_H = 127;
export const MIN_CLUSTER_SCALE = 0.6;
const CLUSTER_W = 368;
const CLUSTER_H = 354;
const PAD = 16;
const RING1 = [{ q: 1, r: -1 }, { q: 1, r: 0 }, { q: 0, r: 1 }, { q: -1, r: 1 }, { q: -1, r: 0 }, { q: 0, r: -1 }];
const RING2 = [{ q: 1, r: -2 }, { q: 2, r: -2 }, { q: 2, r: -1 }, { q: 2, r: 0 }, { q: 1, r: 1 }, { q: 0, r: 2 }, { q: -1, r: 2 }, { q: -2, r: 2 }, { q: -2, r: 1 }, { q: -2, r: 0 }, { q: -1, r: -1 }, { q: 0, r: -2 }];
const px = ({ q, r }) => ({ x: HEX_W * (q + r / 2), y: 0.75 * HEX_H * r });

export function hiveLabelWidth(text) {
  return Math.min(Math.max(120, String(text).length * 7.2), 280);
}

export function computeClusterFootprint(itemCount, labelText = "") {
  const visibleItems = Math.min(itemCount, RING1.length + RING2.length);
  const axials = [{ q: 0, r: 0 }, ...RING1.slice(0, Math.min(visibleItems, RING1.length)), ...RING2.slice(0, Math.max(0, visibleItems - RING1.length))];
  const points = axials.map(px);
  const minX = Math.min(...points.map(p => p.x)) - HEX_W / 2;
  const maxX = Math.max(...points.map(p => p.x)) + HEX_W / 2;
  const minY = Math.min(...points.map(p => p.y)) - HEX_H / 2;
  const maxY = Math.max(...points.map(p => p.y)) + HEX_H / 2;
  const w = Math.max(CLUSTER_W, Math.ceil(maxX - minX) + PAD * 2);
  const h = Math.max(CLUSTER_H, Math.ceil(maxY - minY) + PAD * 2);
  const ox = (minX + maxX) / 2, oy = (minY + maxY) / 2;
  const hexes = points.map(p => ({ x: p.x - ox, y: p.y - oy }));
  const bottom = (maxY - minY) / 2;
  // The label is a 12px line, at its natural width; long labels wrap only
  // at a wide maximum so their collision footprint stays finite.
  const labelW = hiveLabelWidth(labelText);
  const labelH = Math.max(18, Math.ceil(String(labelText).length * 7.2 / labelW) * 15);
  return { hexes, w, h, bottom, labelW, labelH, labelY: bottom + 8 };
}

function separated(a, b, dx, dy, gap) {
  // Conservative circle broad phase followed by hex SAT. Hexes are regular
  // pointy-top polygons, with a small clearance for readable separation.
  const radius = g => Math.max(Math.hypot(g.w / 2, g.h / 2), Math.hypot(g.labelW / 2, g.labelY + g.labelH));
  if (Math.hypot(dx, dy) > radius(a) + radius(b) + gap) return true;
  for (const p of a.hexes) for (const q of b.hexes) {
    const cx = -dx + q.x - p.x, cy = -dy + q.y - p.y;
    const axes = [0, Math.PI / 3, -Math.PI / 3];
    let collision = true;
    for (const angle of axes) {
      const ux = Math.cos(angle), uy = Math.sin(angle);
      const extent = HEX_W / 2 * Math.abs(ux) + HEX_H / 4 * Math.abs(uy);
      if (Math.abs(cx * ux + cy * uy) >= 2 * extent + gap) { collision = false; break; }
    }
    if (collision) return false;
  }
  const la = { x: 0, y: a.labelY + a.labelH / 2, w: a.labelW / MIN_CLUSTER_SCALE, h: a.labelH / MIN_CLUSTER_SCALE };
  const lb = { x: -dx, y: -dy + b.labelY + b.labelH / 2, w: b.labelW / MIN_CLUSTER_SCALE, h: b.labelH / MIN_CLUSTER_SCALE };
  const labelHit = (l, hex) => Math.abs(l.x - hex.x) < l.w / 2 + HEX_W / 2 + gap && Math.abs(l.y - hex.y) < l.h / 2 + HEX_H / 2 + gap;
  for (const h of b.hexes) if (labelHit(la, { x: -dx + h.x, y: -dy + h.y })) return false;
  for (const h of a.hexes) if (labelHit(lb, h)) return false;
  if (Math.abs(lb.x - la.x) < (la.w + lb.w) / 2 + gap && Math.abs(lb.y - la.y) < (la.h + lb.h) / 2 + gap) return false;
  return true;
}

export function computeHiveLayout(agents, width, height) {
  if (!agents.length || width <= 0 || height <= 0) return { positions: new Map(), footprints: new Map(), scale: 1, contentW: width, contentH: height };
  const byId = new Map(agents.map(a => [a.id, a]));
  const roots = agents.filter(a => !a.parentId || !byId.has(a.parentId)).slice().sort((a, b) => a.name.localeCompare(b.name));
  const children = new Map();
  for (const agent of agents) {
    if (!byId.has(agent.parentId)) continue;
    const siblings = children.get(agent.parentId) || [];
    siblings.push(agent);
    children.set(agent.parentId, siblings);
  }
  for (const siblings of children.values()) siblings.sort((a, b) => a.name.localeCompare(b.name));
  const order = [];
  const visited = new Set();
  const visit = agent => {
    if (visited.has(agent.id)) return;
    visited.add(agent.id);
    order.push(agent);
    for (const child of children.get(agent.id) || []) visit(child);
  };
  roots.forEach(visit);
  // Cycles have no root; append their members deterministically and visit
  // their descendants once so every agent receives a position.
  agents.slice().sort((a, b) => a.name.localeCompare(b.name)).forEach(visit);
  const footprints = new Map(agents.map(a => [a.id, computeClusterFootprint(a.itemCount, a.labelText ?? a.name)]));
  const local = new Map();
  const aspect = Math.sqrt(width / height), gap = 26;
  const placed = [];
  for (const agent of order) {
    const anchor = local.get(agent.parentId) || { x: 0, y: 0 };
    const g = footprints.get(agent.id);
    for (let k = 0; ; k++) {
      const angle = k * 2.399963229728653;
      const distance = 16 * Math.sqrt(k);
      const p = { x: anchor.x + distance * Math.cos(angle) * aspect, y: anchor.y + distance * Math.sin(angle) / aspect };
      if (placed.every(other => separated(g, other.g, p.x - other.p.x, p.y - other.p.y, gap))) {
        local.set(agent.id, p); placed.push({ p, g }); break;
      }
    }
  }
  const minX = Math.min(...placed.map(({ p, g }) => p.x - Math.max(g.w / 2, g.labelW / 2)));
  const maxX = Math.max(...placed.map(({ p, g }) => p.x + Math.max(g.w / 2, g.labelW / 2)));
  const minY = Math.min(...placed.map(({ p, g }) => p.y - g.h / 2));
  const maxY = Math.max(...placed.map(({ p, g }) => p.y + Math.max(g.h / 2, g.labelY + g.labelH)));
  const boundsW = maxX - minX, boundsH = maxY - minY;
  const fit = Math.min((width - 48) / boundsW, (height - 48) / boundsH);
  const scale = Math.max(MIN_CLUSTER_SCALE, Math.min(1, fit));
  const contentW = Math.max(width, boundsW * scale + 48), contentH = Math.max(height, boundsH * scale + 48);
  const offX = (contentW - boundsW * scale) / 2 - minX * scale;
  const offY = (contentH - boundsH * scale) / 2 - minY * scale;
  const positions = new Map([...local].map(([id, p]) => [id, { x: p.x * scale + offX, y: p.y * scale + offY }]));
  return { positions, footprints, scale, contentW, contentH, fitAllZoom: Math.min(1, width / contentW, height / contentH) };
}
