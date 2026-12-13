import React, { useMemo } from "react";
import { downsampleTooltip, formatCPU, formatMemory, peakPercent } from "../../lib/metrics.js";
import { jsxs as _jsxs, jsx as _jsx, Fragment as _Fragment } from "react/jsx-runtime";
const W = 600, H = 120, LEFT = 40, RIGHT = 590, TOP = 8, BOTTOM = 96;
const niceMax = (n) => [
	.1,
	.25,
	.5,
	1,
	2,
	2.5,
	4,
	5,
	8,
	10,
	16
].find((v) => v >= n) || Math.ceil(n);
export function MetricsChart({ kind, points, runs = [], limit, request, range, hover, onHover, collecting, stopped = false }) {
	const cpu = kind === "cpu";
	const value = (p) => cpu ? p.cpuMillicores / 1e3 : p.memoryBytes / 0x40000000;
	const chartCPUFormat = (millicores) => {
		const peakMillicores = points.reduce((m, p) => Math.max(m, p.cpuMillicores || 0), 0);
		const basis = Math.max(limit?.cpuMillicores || 0, peakMillicores);
		return basis >= 1e3 ? `${(millicores / 1e3).toFixed(2)} CPU` : `${Math.round(millicores)}m CPU`;
	};
	const sampleValue = (p) => cpu ? p.cpuMillicores : p.memoryBytes;
	const chartFmt = (n) => cpu ? chartCPUFormat(n) : formatMemory(n);
	const now = Date.now(), span = {
		"1h": 36e5,
		"6h": 216e5,
		"24h": 864e5,
		"7d": 6048e5
	}[range];
	const start = now - span;
	const visible = points.filter((p) => +new Date(p.t) >= start && +new Date(p.t) <= now).sort((a, b) => +new Date(a.t) - +new Date(b.t));
	const intervals = visible.slice(1).map((p, i) => +new Date(p.t) - +new Date(visible[i].t)).filter((d) => d > 0).sort((a, b) => a - b);
	const sampleMs = intervals.length ? intervals[Math.floor(intervals.length / 2)] : 6e4;
	const peak = visible.reduce((m, p) => Math.max(m, value(p)), 0);
	const last = visible.at(-1);
	const metricLimit = cpu ? limit?.cpuMillicores / 1e3 : limit?.memoryBytes / 0x40000000;
	const metricRequest = cpu ? request?.cpuMillicores / 1e3 : request?.memoryBytes / 0x40000000;
	const max = niceMax(Math.max(metricLimit || 0, peak) * 1.08 || 1);
	const tickLabel = (v) => v.toFixed(3).replace(/0+$/, "").replace(/\.$/, "");
	const x = (ms) => LEFT + (ms - start) / span * (RIGHT - LEFT);
	const y = (v) => BOTTOM - v / max * (BOTTOM - TOP);
	const plot = useMemo(() => {
		const chunks = [];
		visible.forEach((p) => {
			const t = +new Date(p.t);
			const prev = chunks.at(-1);
			if (!prev || t - prev.at(-1).t > sampleMs * 2.5) chunks.push([]);
			chunks.at(-1).push({
				t,
				v: value(p)
			});
		});
		return chunks;
	}, [points, range]);
	const warning = peakPercent(visible.map((p) => ({ value: value(p) })), metricLimit) >= 90;
	const hot = hover != null && hover >= start && hover <= now;
	const slot = visible.find((p) => hover != null && +new Date(p.t) <= hover && +new Date(p.t) + sampleMs > hover);
	const slotMs = sampleMs;
	const onMove = (e) => {
		const rect = e.currentTarget.getBoundingClientRect();
		const px = (e.clientX - rect.left) / rect.width * W;
		if (px < LEFT || px > RIGHT) return onHover(null);
		onHover(start + (px - LEFT) / (RIGHT - LEFT) * span);
	};
	const paths = plot.map((chunk) => chunk.map((p, i) => `${i ? "L" : "M"}${x(p.t)},${y(p.v)}`).join(" "));
	const allPts = plot.flat();
	const gaps = plot.slice(1).map((chunk, i) => [plot[i].at(-1).t + sampleMs, chunk[0].t]).filter(([a, b]) => b - a >= sampleMs * 2.5);
	if (stopped && allPts.length) gaps.push([allPts.at(-1).t + sampleMs, now]);
	const valueIsCurrent = !!last && collecting && now - +new Date(last.t) <= Math.max(9e4, sampleMs * 1.5);
	return /* @__PURE__ */ _jsxs("div", {
		className: "min-w-0",
		children: [/* @__PURE__ */ _jsxs("div", {
			className: "mb-1 flex items-center gap-2 text-[11px]",
			children: [
				/* @__PURE__ */ _jsx("b", {
					className: "uppercase tracking-wide text-muted-foreground",
					children: cpu ? "CPU" : "Memory"
				}),
				/* @__PURE__ */ _jsxs("span", { children: [" ", last ? /* @__PURE__ */ _jsxs(_Fragment, { children: [
					/* @__PURE__ */ _jsx("span", {
						className: "text-muted-foreground",
						children: valueIsCurrent ? "now" : "last"
					}),
					" ",
					/* @__PURE__ */ _jsx("b", { children: chartFmt(sampleValue(last)) }),
					!valueIsCurrent && /* @__PURE__ */ _jsxs("span", {
						className: "text-muted-foreground",
						children: [" · ", new Date(last.t).toLocaleTimeString()]
					})
				] }) : /* @__PURE__ */ _jsx("span", {
					className: "text-muted-foreground",
					children: "no samples in this range"
				})] }),
				peak > 0 && /* @__PURE__ */ _jsxs("span", {
					className: warning ? "text-amber-400" : "text-muted-foreground",
					children: [
						"peak ",
						/* @__PURE__ */ _jsx("b", { children: chartFmt(cpu ? peak * 1e3 : peak * 0x40000000) }),
						metricLimit ? ` (${Math.round(peak / metricLimit * 100)}% of limit)` : "",
						warning ? " ⚠" : ""
					]
				})
			]
		}), /* @__PURE__ */ _jsxs("div", {
			className: "relative",
			children: [/* @__PURE__ */ _jsxs("svg", {
				viewBox: `0 0 ${W} ${H}`,
				className: "block w-full cursor-crosshair",
				onMouseMove: onMove,
				onMouseLeave: () => onHover(null),
				children: [
					/* @__PURE__ */ _jsx("defs", { children: /* @__PURE__ */ _jsxs("pattern", {
						id: `metrics-hatch-${kind}`,
						width: "6",
						height: "6",
						patternTransform: "rotate(45)",
						patternUnits: "userSpaceOnUse",
						children: [/* @__PURE__ */ _jsx("rect", {
							width: "6",
							height: "6",
							fill: "transparent"
						}), /* @__PURE__ */ _jsx("line", {
							x1: "0",
							y1: "0",
							x2: "0",
							y2: "6",
							stroke: "currentColor",
							opacity: ".22",
							strokeWidth: "2"
						})]
					}) }),
					runs.length > 1 && runs.map((run, i) => /* @__PURE__ */ _jsxs("g", { children: [/* @__PURE__ */ _jsx("rect", {
						x: x(run.from),
						y: TOP,
						width: Math.max(3, x(Math.max(run.to, run.from + 6e4)) - x(run.from)),
						height: BOTTOM - TOP,
						fill: "#f59e0b",
						opacity: ".08"
					}), /* @__PURE__ */ _jsxs("text", {
						x: Math.min(RIGHT - 26, Math.max(LEFT + 2, x(run.from) + 3)),
						y: TOP + 10 + i % 2 * 10,
						fill: "#fbbf24",
						fontSize: "9",
						children: ["Run ", i + 1]
					})] }, `${run.pod}-${i}`)),
					gaps.map(([a, b], i) => /* @__PURE__ */ _jsxs("g", { children: [/* @__PURE__ */ _jsx("rect", {
						x: x(a),
						y: TOP,
						width: Math.max(0, x(b) - x(a)),
						height: BOTTOM - TOP,
						fill: `url(#metrics-hatch-${kind})`
					}), x(b) - x(a) > 60 && /* @__PURE__ */ _jsx("text", {
						x: (x(a) + x(b)) / 2,
						y: (TOP + BOTTOM) / 2,
						textAnchor: "middle",
						fontSize: "9",
						fill: "currentColor",
						opacity: ".6",
						children: "agent stopped"
					})] }, i)),
					[
						0,
						.5,
						1
					].map((f) => /* @__PURE__ */ _jsxs("g", { children: [/* @__PURE__ */ _jsx("line", {
						x1: LEFT,
						x2: RIGHT,
						y1: y(max * f),
						y2: y(max * f),
						stroke: "currentColor",
						opacity: ".12"
					}), /* @__PURE__ */ _jsx("text", {
						x: LEFT - 5,
						y: y(max * f) + 3,
						textAnchor: "end",
						fontSize: "9",
						fill: "currentColor",
						opacity: ".55",
						children: cpu ? tickLabel(max * f) : `${tickLabel(max * f)}Gi`
					})] }, f)),
					metricRequest > 0 && /* @__PURE__ */ _jsx("line", {
						x1: LEFT,
						x2: RIGHT,
						y1: y(metricRequest),
						y2: y(metricRequest),
						stroke: "currentColor",
						strokeDasharray: "1 4",
						opacity: ".5"
					}),
					metricLimit > 0 && /* @__PURE__ */ _jsxs(_Fragment, { children: [/* @__PURE__ */ _jsx("line", {
						x1: LEFT,
						x2: RIGHT,
						y1: y(metricLimit),
						y2: y(metricLimit),
						stroke: "#ef4444",
						strokeDasharray: "5 4"
					}), /* @__PURE__ */ _jsxs("text", {
						x: LEFT + 3,
						y: y(metricLimit) - 3,
						fill: "#ef7777",
						fontSize: "9",
						children: ["limit ", chartFmt(cpu ? metricLimit * 1e3 : metricLimit * 0x40000000)]
					})] }),
					paths.map((d, i) => /* @__PURE__ */ _jsx("path", {
						d,
						fill: "none",
						stroke: cpu ? "#22c1ee" : "#c084fc",
						strokeWidth: "1.5"
					}, i)),
					plot.filter((chunk) => chunk.length === 1).map((chunk, i) => /* @__PURE__ */ _jsx("circle", {
						cx: x(chunk[0].t),
						cy: y(chunk[0].v),
						r: "3",
						fill: cpu ? "#22c1ee" : "#c084fc"
					}, i)),
					hot && /* @__PURE__ */ _jsx("line", {
						x1: x(hover),
						x2: x(hover),
						y1: TOP,
						y2: BOTTOM,
						stroke: "#aaa",
						opacity: ".65"
					}),
					hot && slot && /* @__PURE__ */ _jsx("circle", {
						cx: x(+new Date(slot.t)),
						cy: y(value(slot)),
						r: "3",
						fill: cpu ? "#22c1ee" : "#c084fc"
					}),
					/* @__PURE__ */ _jsx("text", {
						x: LEFT,
						y: H - 3,
						fontSize: "9",
						fill: "currentColor",
						opacity: ".6",
						children: new Date(start).toLocaleTimeString()
					}),
					/* @__PURE__ */ _jsx("text", {
						x: RIGHT,
						y: H - 3,
						textAnchor: "end",
						fontSize: "9",
						fill: "currentColor",
						opacity: ".6",
						children: new Date(now).toLocaleTimeString()
					})
				]
			}), hot && /* @__PURE__ */ _jsx("div", {
				className: "pointer-events-none absolute top-2 z-10 rounded bg-popover px-2 py-1 text-[10px] shadow",
				style: { left: `${Math.min(80, Math.max(2, x(hover) / W * 100))}%` },
				children: slot ? /* @__PURE__ */ _jsxs(_Fragment, { children: [
					/* @__PURE__ */ _jsx("div", {
						className: "text-muted-foreground",
						children: downsampleTooltip(slot, slotMs)
					}),
					/* @__PURE__ */ _jsx("b", { children: chartFmt(sampleValue(slot)) }),
					metricLimit > 0 ? ` (${Math.round(value(slot) / metricLimit * 100)}% of limit)` : ""
				] }) : /* @__PURE__ */ _jsx("span", {
					className: "text-muted-foreground",
					children: "no sample"
				})
			})]
		})]
	});
}
