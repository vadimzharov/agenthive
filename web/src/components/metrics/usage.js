import { formatCPU, formatMemory } from "../../lib/metrics.js";

export { formatCPU, formatMemory };

export function memoryBarModel(memory) {
  if (!memory || !Number.isFinite(memory.limitBytes) || memory.limitBytes <= 0) return null;
  const value = Math.max(0, memory.workingSetBytes || 0);
  const ratio = value / memory.limitBytes;
  return { percent: Math.min(100, ratio * 100), hot: ratio >= 0.9 };
}

export function sparklineCoordinates(points, width = 72, height = 22, now = Date.now(), intervalMs = 60000) {
  if (!points?.length) return [];
  const cutoff = now - 3600000;
  const visible = points.filter((point) => +new Date(point.t) >= cutoff && +new Date(point.t) <= now).sort((a, b) => +new Date(a.t) - +new Date(b.t));
  if (!visible.length) return [];
  const values = visible.map((point) => Math.max(0, point.cpuMillicores || 0));
  const max = Math.max(1, ...values);
  return visible.map((point, index) => {
    const t = +new Date(point.t);
    const previous = index > 0 ? +new Date(visible[index - 1].t) : null;
    return {
      x: ((t - cutoff) / 3600000) * width,
      y: height - 1 - (values[index] / max) * (height - 2),
      breakBefore: previous != null && t - previous > intervalMs * 2.5,
    };
  });
}

export function formatCPUCell(millicores, limitMillicores) {
  const value = formatCPU(millicores).replace(/ CPU$/, "");
  if (!Number.isFinite(limitMillicores) || limitMillicores <= 0) return value;
  const limit = formatCPU(limitMillicores).replace(/ CPU$/, "").replace(/\.00$/, "");
  return `${value} / ${limit}`;
}
