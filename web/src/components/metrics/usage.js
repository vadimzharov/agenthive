export function memoryBarModel(memory) {
  if (!memory || !Number.isFinite(memory.limitBytes) || memory.limitBytes <= 0) return null;
  const value = Math.max(0, memory.workingSetBytes || 0);
  const ratio = value / memory.limitBytes;
  return { percent: Math.min(100, ratio * 100), hot: ratio >= 0.9 };
}

export function sparklineCoordinates(points, width = 72, height = 22) {
  if (!points?.length) return [];
  const values = points.map((point) => Math.max(0, point.cpuMillicores || 0));
  const max = Math.max(1, ...values);
  return values.map((value, index) => ({
    x: values.length === 1 ? width / 2 : (index / (values.length - 1)) * width,
    y: height - 1 - (value / max) * (height - 2),
  }));
}

export function formatMemory(bytes) {
  if (bytes < 1024) return `${bytes} B`;
  const mib = bytes / (1024 * 1024);
  if (mib < 1024) return `${mib >= 10 ? Math.round(mib) : mib.toFixed(1)} MiB`;
  return `${(mib / 1024).toFixed(1)} GiB`;
}

export function formatCPU(millicores) {
  return millicores < 100 ? `${millicores}m` : `${(millicores / 1000).toFixed(2)} CPU`;
}
