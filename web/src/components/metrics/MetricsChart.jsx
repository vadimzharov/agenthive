import React, { useMemo } from "react";
import { downsampleTooltip, formatCPU, formatMemory, peakPercent } from "../../lib/metrics.js";

const W = 600, H = 120, LEFT = 40, RIGHT = 590, TOP = 8, BOTTOM = 96;
const niceMax = (n) => [0.1, 0.25, 0.5, 1, 2, 2.5, 4, 5, 8, 10, 16].find((v) => v >= n) || Math.ceil(n);

export function MetricsChart({ kind, points, runs = [], limit, request, range, hover, onHover, collecting, stopped = false }) {
  const cpu = kind === "cpu";
  const value = (p) => cpu ? p.cpuMillicores / 1000 : p.memoryBytes / 1073741824;
  const chartCPUFormat = (millicores) => {
    const peakMillicores = points.reduce((m, p) => Math.max(m, p.cpuMillicores || 0), 0);
    const basis = Math.max(limit?.cpuMillicores || 0, peakMillicores);
    return basis >= 1000 ? `${(millicores / 1000).toFixed(2)} CPU` : `${Math.round(millicores)}m CPU`;
  };
  const sampleValue = (p) => cpu ? p.cpuMillicores : p.memoryBytes;
  const chartFmt = (n) => cpu ? chartCPUFormat(n) : formatMemory(n);
  const now = Date.now(), span = ({ "1h": 3600000, "6h": 21600000, "24h": 86400000, "7d": 604800000 })[range];
  const start = now - span;
  const visible = points.filter((p) => +new Date(p.t) >= start && +new Date(p.t) <= now).sort((a, b) => +new Date(a.t) - +new Date(b.t));
  const intervals = visible.slice(1).map((p, i) => +new Date(p.t) - +new Date(visible[i].t)).filter((d) => d > 0).sort((a, b) => a - b);
  const sampleMs = intervals.length ? intervals[Math.floor(intervals.length / 2)] : 60000;
  const peak = visible.reduce((m, p) => Math.max(m, value(p)), 0);
  const last = visible.at(-1);
  const metricLimit = cpu ? limit?.cpuMillicores / 1000 : limit?.memoryBytes / 1073741824;
  const metricRequest = cpu ? request?.cpuMillicores / 1000 : request?.memoryBytes / 1073741824;
  const max = niceMax(Math.max(metricLimit || 0, peak) * 1.08 || 1);
  const tickLabel = (v) => v.toFixed(3).replace(/0+$/, "").replace(/\.$/, "");
  const x = (ms) => LEFT + ((ms - start) / span) * (RIGHT - LEFT);
  const y = (v) => BOTTOM - v / max * (BOTTOM - TOP);
  const plot = useMemo(() => {
    const chunks = [];
    visible.forEach((p) => {
      const t = +new Date(p.t);
      const prev = chunks.at(-1);
      if (!prev || t - prev.at(-1).t > sampleMs * 2.5) chunks.push([]);
      chunks.at(-1).push({ t, v: value(p) });
    });
    return chunks;
  }, [points, range]);
  const warning = peakPercent(visible.map((p) => ({ value: value(p) })), metricLimit) >= 90;
  const hot = hover != null && hover >= start && hover <= now;
  const slot = visible.find((p) => hover != null && +new Date(p.t) <= hover && +new Date(p.t) + sampleMs > hover);
  const slotMs = sampleMs;
  const onMove = (e) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const px = ((e.clientX - rect.left) / rect.width) * W;
    if (px < LEFT || px > RIGHT) return onHover(null);
    onHover(start + ((px - LEFT) / (RIGHT - LEFT)) * span);
  };
  const paths = plot.map((chunk) => chunk.map((p, i) => `${i ? "L" : "M"}${x(p.t)},${y(p.v)}`).join(" "));
  const allPts = plot.flat();
  const gaps = plot.slice(1).map((chunk, i) => [plot[i].at(-1).t + sampleMs, chunk[0].t]).filter(([a, b]) => b - a >= sampleMs * 2.5);
  if (stopped && allPts.length) gaps.push([allPts.at(-1).t + sampleMs, now]);
  const valueIsCurrent = !!last && collecting && now - +new Date(last.t) <= Math.max(90000, sampleMs * 1.5);
  return <div className="min-w-0">
    <div className="mb-1 flex items-center gap-2 text-[11px]"><b className="uppercase tracking-wide text-muted-foreground">{cpu ? "CPU" : "Memory"}</b>
      <span> {last ? <><span className="text-muted-foreground">{valueIsCurrent ? "now" : "last"}</span> <b>{chartFmt(sampleValue(last))}</b>{!valueIsCurrent && <span className="text-muted-foreground"> · {new Date(last.t).toLocaleTimeString()}</span>}</> : <span className="text-muted-foreground">no samples in this range</span>}</span>
      {peak > 0 && <span className={warning ? "text-amber-400" : "text-muted-foreground"}>peak <b>{chartFmt(cpu ? peak * 1000 : peak * 1073741824)}</b>{metricLimit ? ` (${Math.round(peak / metricLimit * 100)}% of limit)` : ""}{warning ? " ⚠" : ""}</span>}
    </div>
    <div className="relative">
      <svg viewBox={`0 0 ${W} ${H}`} className="block w-full cursor-crosshair" onMouseMove={onMove} onMouseLeave={() => onHover(null)}>
        <defs><pattern id={`metrics-hatch-${kind}`} width="6" height="6" patternTransform="rotate(45)" patternUnits="userSpaceOnUse"><rect width="6" height="6" fill="transparent"/><line x1="0" y1="0" x2="0" y2="6" stroke="currentColor" opacity=".22" strokeWidth="2"/></pattern></defs>
        {runs.length > 1 && runs.map((run, i) => <g key={`${run.pod}-${i}`}><rect x={x(run.from)} y={TOP} width={Math.max(3, x(Math.max(run.to, run.from + 60000)) - x(run.from))} height={BOTTOM - TOP} fill="#f59e0b" opacity=".08"/><text x={Math.min(RIGHT - 26, Math.max(LEFT + 2, x(run.from) + 3))} y={TOP + 10 + (i % 2) * 10} fill="#fbbf24" fontSize="9">Run {i + 1}</text></g>)}
        {gaps.map(([a, b], i) => <g key={i}><rect x={x(a)} y={TOP} width={Math.max(0, x(b) - x(a))} height={BOTTOM - TOP} fill={`url(#metrics-hatch-${kind})`}/>{x(b) - x(a) > 60 && <text x={(x(a) + x(b)) / 2} y={(TOP + BOTTOM) / 2} textAnchor="middle" fontSize="9" fill="currentColor" opacity=".6">agent stopped</text>}</g>)}
        {[0, .5, 1].map((f) => <g key={f}><line x1={LEFT} x2={RIGHT} y1={y(max * f)} y2={y(max * f)} stroke="currentColor" opacity=".12"/><text x={LEFT - 5} y={y(max * f) + 3} textAnchor="end" fontSize="9" fill="currentColor" opacity=".55">{cpu ? tickLabel(max * f) : `${tickLabel(max * f)}Gi`}</text></g>)}
        {metricRequest > 0 && <line x1={LEFT} x2={RIGHT} y1={y(metricRequest)} y2={y(metricRequest)} stroke="currentColor" strokeDasharray="1 4" opacity=".5"/>}
        {metricLimit > 0 && <><line x1={LEFT} x2={RIGHT} y1={y(metricLimit)} y2={y(metricLimit)} stroke="#ef4444" strokeDasharray="5 4"/><text x={LEFT + 3} y={y(metricLimit) - 3} fill="#ef7777" fontSize="9">limit {chartFmt(cpu ? metricLimit * 1000 : metricLimit * 1073741824)}</text></>}
        {paths.map((d, i) => <path key={i} d={d} fill="none" stroke={cpu ? "#22c1ee" : "#c084fc"} strokeWidth="1.5"/>)}
        {plot.filter((chunk) => chunk.length === 1).map((chunk, i) => <circle key={i} cx={x(chunk[0].t)} cy={y(chunk[0].v)} r="3" fill={cpu ? "#22c1ee" : "#c084fc"}/>)}
        {hot && <line x1={x(hover)} x2={x(hover)} y1={TOP} y2={BOTTOM} stroke="#aaa" opacity=".65"/>}
        {hot && slot && <circle cx={x(+new Date(slot.t))} cy={y(value(slot))} r="3" fill={cpu ? "#22c1ee" : "#c084fc"}/>}
        <text x={LEFT} y={H - 3} fontSize="9" fill="currentColor" opacity=".6">{new Date(start).toLocaleTimeString()}</text><text x={RIGHT} y={H - 3} textAnchor="end" fontSize="9" fill="currentColor" opacity=".6">{new Date(now).toLocaleTimeString()}</text>
      </svg>
      {hot && <div className="pointer-events-none absolute top-2 z-10 rounded bg-popover px-2 py-1 text-[10px] shadow" style={{ left: `${Math.min(80, Math.max(2, (x(hover) / W) * 100))}%` }}>{slot ? <><div className="text-muted-foreground">{downsampleTooltip(slot, slotMs)}</div><b>{chartFmt(sampleValue(slot))}</b>{metricLimit > 0 ? ` (${Math.round(value(slot) / metricLimit * 100)}% of limit)` : ""}</> : <span className="text-muted-foreground">no sample</span>}</div>}
    </div>
  </div>;
}
