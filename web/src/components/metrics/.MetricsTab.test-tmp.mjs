import React, { useEffect, useMemo, useState } from "react";
import { api } from "../../lib/api.js";
import { formatCPU, formatMemory, formatPodCount, initialMetricsRange, showsResourceRequests } from "../../lib/metrics.js";
import { MetricsChart } from "./.MetricsChart.test-tmp.mjs";
import { jsxs as _jsxs, jsx as _jsx, Fragment as _Fragment } from "react/jsx-runtime";
const RANGES = [
	"1h",
	"6h",
	"24h",
	"7d"
];
export function MetricsTab({ instance, status }) {
	const id = instance.spec.id;
	const isTask = instance.spec.mode === "task";
	const finished = isTask && ["Succeeded", "Failed"].includes(instance.taskStatus);
	const [range, setRange] = useState(finished ? "7d" : "24h");
	const [rangeTouched, setRangeTouched] = useState(false);
	const [rangeDecided, setRangeDecided] = useState(false);
	const [liveStatus, setLiveStatus] = useState(status);
	const [payload, setPayload] = useState(null);
	const [error, setError] = useState("");
	const [hover, setHover] = useState(null);
	useEffect(() => {
		if (finished) setRange("7d");
	}, [finished]);
	useEffect(() => {
		let active = true;
		const load = () => {
			api.getInstanceMetrics(id, range).then((data) => {
				if (active) {
					setPayload(data);
					setError("");
				}
			}).catch((e) => {
				if (active) setError(e.message);
			});
			api.getMetricsStatus().then((value) => {
				if (active) setLiveStatus(value);
			}).catch(() => {});
		};
		load();
		const timer = setInterval(load, 3e4);
		return () => {
			active = false;
			clearInterval(timer);
		};
	}, [id, range]);
	const groups = useMemo(() => {
		const by = new Map();
		for (const s of payload?.series || []) {
			const key = s.component || "other";
			if (!by.has(key)) by.set(key, {
				component: key,
				series: []
			});
			by.get(key).series.push(s);
		}
		return [...by.values()].map((group) => {
			const containers = new Map();
			for (const s of group.series) {
				if (!containers.has(s.container)) containers.set(s.container, {
					...s,
					points: [],
					runs: []
				});
				const combined = containers.get(s.container);
				combined.points.push(...s.points || []);
				const times = (s.points || []).map((p) => +new Date(p.t));
				if (times.length) combined.runs.push({
					from: Math.min(...times),
					to: Math.max(...times),
					pod: s.pod
				});
				if (!combined._latest || s.points?.at(-1) && +new Date(s.points.at(-1).t) > combined._latest) {
					combined.requests = s.requests;
					combined.limits = s.limits;
					combined._latest = +(s.points?.at(-1) ? new Date(s.points.at(-1).t) : 0);
				}
			}
			return {
				...group,
				series: [...containers.values()].map(({ _latest, ...s }) => ({
					...s,
					runs: s.runs.sort((a, b) => a.from - b.from)
				}))
			};
		});
	}, [payload]);
	const samples = (payload?.series || []).flatMap((s) => s.points || []);
	const first = samples.length ? samples.reduce((a, p) => +new Date(a.t) < +new Date(p.t) ? a : p).t : null;
	// Decide the default range exactly once, when the first metrics payload arrives,
	// so a young agent opens on 1 h and a second payload (refresh) doesn't override it.
	useEffect(() => {
		if (rangeDecided || rangeTouched || payload === null) return;
		const suggested = initialMetricsRange({
			finished,
			firstSampleAt: first
		});
		if (suggested) setRange(suggested);
		setRangeDecided(true);
	}, [
		payload,
		finished,
		first,
		rangeDecided,
		rangeTouched
	]);
	const hasHistory = samples.length > 0;
	const collecting = liveStatus?.collecting === true;
	const unavailable = liveStatus?.available === false || payload?.available === false;
	const reason = liveStatus?.reason || payload?.reason;
	const currentUnavailable = unavailable && !hasHistory;
	const unit = (n, fmt) => n == null || Number(n) <= 0 ? "none" : fmt(n);
	return /* @__PURE__ */ _jsx("div", {
		className: "h-full overflow-y-auto px-6 py-5",
		children: /* @__PURE__ */ _jsxs("div", {
			className: "mx-auto max-w-7xl space-y-4",
			children: [unavailable && hasHistory && /* @__PURE__ */ _jsxs("div", {
				className: "rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-xs text-amber-300",
				children: [
					"⚠ Not collecting since ",
					liveStatus?.lastCollection?.at ? new Date(liveStatus.lastCollection.at).toLocaleTimeString([], {
						hour: "2-digit",
						minute: "2-digit"
					}) : "—",
					": metrics-server is not reachable. The history below is kept, and collection resumes on its own when metrics-server answers again."
				]
			}), currentUnavailable ? /* @__PURE__ */ _jsxs("div", {
				className: "flex min-h-56 flex-col items-center justify-center rounded-xl border border-dashed border-border text-center",
				children: [
					/* @__PURE__ */ _jsx("div", {
						className: "text-2xl text-muted-foreground",
						children: "⊘"
					}),
					/* @__PURE__ */ _jsx("h2", {
						className: "mt-3 text-sm font-semibold",
						children: "Metrics are unavailable"
					}),
					/* @__PURE__ */ _jsx("p", {
						className: "mt-2 text-xs text-muted-foreground",
						children: "metrics-server is not installed or not reachable, so AgentHive can't collect CPU and memory use."
					}),
					/* @__PURE__ */ _jsxs("p", {
						className: "mt-2 max-w-xl font-mono text-[11px] text-muted-foreground",
						children: ["reason: ", reason || "metrics.k8s.io is unavailable"]
					}),
					/* @__PURE__ */ _jsxs("p", {
						className: "mt-3 text-xs",
						children: [
							/* @__PURE__ */ _jsx("a", {
								className: "text-amber-400 hover:underline",
								href: "/docs/admin/install/",
								children: "How to install metrics-server"
							}),
							" · ",
							/* @__PURE__ */ _jsx("a", {
								className: "text-amber-400 hover:underline",
								href: "/docs/use/agent-page/",
								children: "About agent metrics"
							})
						]
					})
				]
			}) : /* @__PURE__ */ _jsxs(_Fragment, { children: [
				/* @__PURE__ */ _jsxs("div", {
					className: "flex flex-wrap items-center justify-between gap-3",
					children: [/* @__PURE__ */ _jsx("div", {
						className: "inline-flex overflow-hidden rounded-md border border-border",
						children: RANGES.map((r) => /* @__PURE__ */ _jsx("button", {
							className: `px-3 py-1.5 text-xs ${range === r ? "bg-amber-500/15 font-semibold text-amber-300" : "text-muted-foreground hover:text-foreground"}`,
							onClick: () => {
								setRangeTouched(true);
								setRange(r);
							},
							children: r === "1h" ? "1 hour" : r === "6h" ? "6 hours" : r === "24h" ? "24 hours" : "7 days"
						}, r))
					}), /* @__PURE__ */ _jsxs("span", {
						className: "text-[11px] text-muted-foreground",
						children: [
							"from ",
							liveStatus?.source || "metrics-server",
							" · every ",
							liveStatus?.interval || "1m",
							" · kept ",
							liveStatus?.retention || "7d"
						]
					})]
				}),
				/* @__PURE__ */ _jsxs("div", {
					className: "flex gap-4 text-[10px] text-muted-foreground",
					children: [
						/* @__PURE__ */ _jsxs("span", { children: [/* @__PURE__ */ _jsx("i", { className: "mr-1 inline-block w-5 border-t border-dashed border-red-400" }), "limit"] }),
						/* @__PURE__ */ _jsxs("span", { children: [/* @__PURE__ */ _jsx("i", { className: "mr-1 inline-block w-5 border-t border-dotted" }), "request"] }),
						range === "7d" && /* @__PURE__ */ _jsx("span", { children: "//// no samples (agent stopped)" }),
						payload?.truncated && /* @__PURE__ */ _jsx("span", {
							className: "text-amber-400",
							children: "History is truncated to the newest samples that fit."
						})
					]
				}),
				error && /* @__PURE__ */ _jsxs("div", {
					className: "text-sm text-destructive",
					children: ["Failed to load metrics: ", error]
				}),
				!error && !groups.length && /* @__PURE__ */ _jsx("div", {
					className: "rounded-lg border border-dashed border-border p-8 text-center text-sm text-muted-foreground",
					children: collecting ? "Metrics were just turned on; the first sample arrives within a minute." : "No metrics have been collected for this agent yet."
				}),
				groups.map(({ component, series }) => {
					const label = component === "agent" || component === "task" ? isTask ? "Task pod" : "Agent pod" : component === "buildkit" ? "BuildKit" : component === "clone" || component === "clone-job" ? "Clone job" : component;
					const pods = [...new Set(series.flatMap((s) => s.runs.map((r) => r.pod).concat(s.pod).filter(Boolean)))];
					const ns = component === "Sandbox" ? series[0]?.namespace : component === "buildkit" ? `hive-${id}-build` : instance.spec.namespace;
					const sandboxLatest = component === "Sandbox" ? (series[0]?.points || []).reduce((latest, point) => !latest || +new Date(point.t) > +new Date(latest.t) ? point : latest, null) : null;
					const sandboxPodCount = sandboxLatest?.podCount;
					return /* @__PURE__ */ _jsxs("section", {
						className: "overflow-hidden rounded-xl border border-border bg-card",
						children: [
							/* @__PURE__ */ _jsxs("header", {
								className: "flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-3",
								children: [/* @__PURE__ */ _jsxs("div", {
									className: "flex items-baseline gap-3",
									children: [/* @__PURE__ */ _jsx("b", {
										className: "text-xs",
										children: label
									}), /* @__PURE__ */ _jsx("span", {
										className: "font-mono text-[10px] text-muted-foreground",
										children: component === "Sandbox" ? `${ns || "sandbox namespace"} · ${formatPodCount(sandboxPodCount ?? 0)}` : `${pods.join(", ")} · ${ns}`
									})]
								}), /* @__PURE__ */ _jsx("span", {
									className: "text-[10px] text-muted-foreground",
									children: component === "buildkit" ? "Deployment · its own namespace" : component === "Sandbox" ? "Kubernetes sandbox" : isTask ? "Job · one pod per run" : "StatefulSet"
								})]
							}),
							(component === "clone" || component === "clone-job") && /* @__PURE__ */ _jsx("div", {
								className: "px-4 pt-3 text-[11px] text-amber-400",
								children: "ⓘ short-lived; some runs may have no samples"
							}),
							series.map((s, index) => /* @__PURE__ */ _jsxs("div", {
								className: "grid grid-cols-1 gap-4 border-b border-border/70 p-4 last:border-b-0 lg:grid-cols-[145px_minmax(0,1fr)_minmax(0,1fr)]",
								children: [
									/* @__PURE__ */ _jsxs("div", {
										className: "space-y-1 text-[11px]",
										children: [
											/* @__PURE__ */ _jsx("b", {
												className: "font-mono text-xs",
												children: s.container
											}),
											showsResourceRequests(component) && /* @__PURE__ */ _jsxs("div", {
												className: "pt-2 text-muted-foreground",
												children: [
													"requests: CPU ",
													unit(s.requests?.cpuMillicores, formatCPU),
													" · memory ",
													unit(s.requests?.memoryBytes, formatMemory)
												]
											}),
											/* @__PURE__ */ _jsxs("div", {
												className: "text-muted-foreground",
												children: [
													"limits: CPU ",
													unit(s.limits?.cpuMillicores, formatCPU),
													" · memory ",
													unit(s.limits?.memoryBytes, formatMemory)
												]
											})
										]
									}),
									/* @__PURE__ */ _jsx(MetricsChart, {
										kind: "cpu",
										points: s.points || [],
										runs: isTask ? s.runs : [],
										limit: s.limits,
										request: s.requests,
										range,
										hover,
										onHover: setHover,
										collecting: !unavailable,
										stopped: instance.spec.stopped && component !== "buildkit"
									}),
									/* @__PURE__ */ _jsx(MetricsChart, {
										kind: "mem",
										points: s.points || [],
										runs: isTask ? s.runs : [],
										limit: s.limits,
										request: s.requests,
										range,
										hover,
										onHover: setHover,
										collecting: !unavailable,
										stopped: instance.spec.stopped && component !== "buildkit"
									})
								]
							}, `${s.container}-${index}`))
						]
					}, component);
				})
			] })]
		})
	});
}
