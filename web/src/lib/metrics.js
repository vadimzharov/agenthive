export const RANGE_MS = { "1h": 3600000, "6h": 21600000, "24h": 86400000, "7d": 604800000 };

export function formatCPU(millicores) {
  if (millicores == null) return "–";
  return millicores < 100 ? `${Math.round(millicores)}m CPU` : `${(millicores / 1000).toFixed(2)} CPU`;
}

export function formatMemory(bytes) {
  if (bytes == null) return "–";
  if (bytes < 1048576) return `${Math.round(bytes / 1024)} KiB`;
  const mib = bytes / 1048576;
  return mib < 1024 ? `${Math.round(mib)} MiB` : `${(mib / 1024).toFixed(2)} GiB`;
}

export function formatPodCount(count) {
  return `${count} ${count === 1 ? "pod" : "pods"}`;
}

export function showsResourceRequests(component) {
  return component !== "Sandbox";
}

export function peakPercent(points, limit) {
  if (!limit) return null;
  const peak = points.reduce((max, point) => Math.max(max, point.value ?? 0), 0);
  return peak ? Math.round(peak / limit * 100) : 0;
}

export function splitGaps(points, intervalMs = 60000) {
  const sorted = [...points].sort((a, b) => +new Date(a.t) - +new Date(b.t));
  const gaps = [];
  for (let i = 1; i < sorted.length; i++) {
    const from = +new Date(sorted[i - 1].t) + intervalMs;
    const to = +new Date(sorted[i].t);
    if (to - from >= intervalMs * 2) gaps.push({ from, to });
  }
  return gaps;
}

export function downsampleTooltip(point, intervalMs) {
  const start = new Date(point.t);
  const end = new Date(+start + intervalMs);
  return intervalMs > 60000 ? `${start.toLocaleString()}–${end.toLocaleTimeString()} · max` : start.toLocaleString();
}

// Decide the default range for a Metrics tab based on the first loaded payload.
// Returns "7d" for finished tasks, "1h" when the first sample is < 1 h old,
// or null to keep the component's existing default (24 h).
export function initialMetricsRange({ finished, firstSampleAt, now = Date.now() }) {
  if (finished) return "7d";
  if (firstSampleAt && now - +new Date(firstSampleAt) < RANGE_MS["1h"]) return "1h";
  return null;
}
