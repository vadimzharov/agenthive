import React, { useEffect, useMemo, useState } from "react";
import { api } from "../../lib/api.js";
import { formatCPU, formatMemory, formatPodCount, RANGE_MS, showsResourceRequests } from "../../lib/metrics.js";
import { MetricsChart } from "./MetricsChart.jsx";

const RANGES = ["1h", "6h", "24h", "7d"];
const dt = (v) => v ? new Date(v).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "—";

export function MetricsTab({ instance, status }) {
  const id = instance.spec.id;
  const isTask = instance.spec.mode === "task";
  const finished = isTask && ["Succeeded", "Failed"].includes(instance.taskStatus);
  const [range, setRange] = useState(finished ? "7d" : "24h");
  const [rangeTouched, setRangeTouched] = useState(false);
  const [liveStatus, setLiveStatus] = useState(status);
  const [payload, setPayload] = useState(null);
  const [error, setError] = useState("");
  const [hover, setHover] = useState(null);
  useEffect(() => { if (finished) setRange("7d"); }, [finished]);
  useEffect(() => {
    let active = true;
    const load = () => {
      api.getInstanceMetrics(id, range).then((data) => { if (active) { setPayload(data); setError(""); } }).catch((e) => { if (active) setError(e.message); });
      api.getMetricsStatus().then((value) => { if (active) setLiveStatus(value); }).catch(() => {});
    };
    load(); const timer = setInterval(load, 30000);
    return () => { active = false; clearInterval(timer); };
  }, [id, range]);
  const groups = useMemo(() => {
    const by = new Map();
    for (const s of payload?.series || []) {
      const key = s.component || "other";
      if (!by.has(key)) by.set(key, { component: key, series: [] });
      by.get(key).series.push(s);
    }
    return [...by.values()].map((group) => {
      const containers = new Map();
      for (const s of group.series) {
        if (!containers.has(s.container)) containers.set(s.container, { ...s, points: [], runs: [] });
        const combined = containers.get(s.container);
        combined.points.push(...(s.points || []));
        const times = (s.points || []).map((p) => +new Date(p.t));
        if (times.length) combined.runs.push({ from: Math.min(...times), to: Math.max(...times), pod: s.pod });
        if (!combined._latest || (s.points?.at(-1) && +new Date(s.points.at(-1).t) > combined._latest)) {
          combined.requests = s.requests; combined.limits = s.limits;
          combined._latest = +(s.points?.at(-1) ? new Date(s.points.at(-1).t) : 0);
        }
      }
      return { ...group, series: [...containers.values()].map(({ _latest, ...s }) => ({ ...s, runs: s.runs.sort((a, b) => a.from - b.from) })) };
    });
  }, [payload]);
  const samples = (payload?.series || []).flatMap((s) => s.points || []);
  const first = samples.length ? samples.reduce((a, p) => +new Date(a.t) < +new Date(p.t) ? a : p).t : null;
  useEffect(() => {
    if (!rangeTouched && !finished && first && Date.now() - +new Date(first) < RANGE_MS["1h"]) setRange("1h");
  }, [first, finished, rangeTouched]);
  const hasHistory = samples.length > 0;
  const collecting = liveStatus?.collecting === true;
  const unavailable = liveStatus?.available === false || payload?.available === false;
  const reason = liveStatus?.reason || payload?.reason;
  const currentUnavailable = unavailable && !hasHistory;
  const since = status?.lastCollection?.at || first;
  const unit = (n, fmt) => n == null || Number(n) <= 0 ? "none" : fmt(n);
  return <div className="h-full overflow-y-auto px-6 py-5">
    <div className="mx-auto max-w-7xl space-y-4">
      {collecting && <div className="rounded-lg border border-sky-500/40 bg-sky-500/10 px-4 py-3 text-xs text-sky-300">Collecting since {dt(since)}. Metrics are kept from the moment the feature was turned on; there's no history from before it.</div>}
      {unavailable && hasHistory && <div className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-xs text-amber-300">⚠ Not collecting since {dt(liveStatus?.lastCollection?.at)}: metrics-server is not reachable. The history below is kept, and collection resumes on its own when metrics-server answers again.</div>}
      {currentUnavailable ? <div className="flex min-h-56 flex-col items-center justify-center rounded-xl border border-dashed border-border text-center"><div className="text-2xl text-muted-foreground">⊘</div><h2 className="mt-3 text-sm font-semibold">Metrics are unavailable</h2><p className="mt-2 text-xs text-muted-foreground">metrics-server is not installed or not reachable, so AgentHive can't collect CPU and memory use.</p><p className="mt-2 max-w-xl font-mono text-[11px] text-muted-foreground">reason: {reason || "metrics.k8s.io is unavailable"}</p><p className="mt-3 text-xs"><a className="text-amber-400 hover:underline" href="/docs/admin/install/">How to install metrics-server</a> · <a className="text-amber-400 hover:underline" href="/docs/use/agent-page/">About agent metrics</a></p></div>
      : <>
        {!collecting && first && Date.now() - +new Date(first) < RANGE_MS["1h"] && <div className="rounded-lg border border-sky-500/40 bg-sky-500/10 px-4 py-3 text-xs text-sky-300">Collecting since {dt(first)}. Metrics are kept from the moment the feature was turned on; there's no history from before it.</div>}
        <div className="flex flex-wrap items-center justify-between gap-3"><div className="inline-flex overflow-hidden rounded-md border border-border">{RANGES.map((r) => <button key={r} className={`px-3 py-1.5 text-xs ${range === r ? "bg-amber-500/15 font-semibold text-amber-300" : "text-muted-foreground hover:text-foreground"}`} onClick={() => { setRangeTouched(true); setRange(r); }}>{r === "1h" ? "1 hour" : r === "6h" ? "6 hours" : r === "24h" ? "24 hours" : "7 days"}</button>)}</div><span className="text-[11px] text-muted-foreground">from {liveStatus?.source || "metrics-server"} · every {liveStatus?.interval || "1m"} · kept {liveStatus?.retention || "7d"}</span></div>
        <div className="flex gap-4 text-[10px] text-muted-foreground"><span><i className="mr-1 inline-block w-5 border-t border-dashed border-red-400"/>limit</span><span><i className="mr-1 inline-block w-5 border-t border-dotted"/>request</span>{range === "7d" && <span>//// no samples (agent stopped)</span>}{payload?.truncated && <span className="text-amber-400">History is truncated to the newest samples that fit.</span>}</div>
        {error && <div className="text-sm text-destructive">Failed to load metrics: {error}</div>}
        {!error && !groups.length && !collecting && <div className="rounded-lg border border-dashed border-border p-8 text-center text-sm text-muted-foreground">No metrics have been collected for this agent yet.</div>}
        {groups.map(({ component, series }) => {
          const label = component === "agent" || component === "task" ? isTask ? "Task pod" : "Agent pod" : component === "buildkit" ? "BuildKit" : component === "clone" || component === "clone-job" ? "Clone job" : component;
          const pods = [...new Set(series.flatMap((s) => s.runs.map((r) => r.pod).concat(s.pod).filter(Boolean)))];
          const ns = component === "Sandbox" ? series[0]?.namespace : component === "buildkit" ? `hive-${id}-build` : instance.spec.namespace;
          const sandboxLatest = component === "Sandbox" ? (series[0]?.points || []).reduce((latest, point) => !latest || +new Date(point.t) > +new Date(latest.t) ? point : latest, null) : null;
          const sandboxPodCount = sandboxLatest?.podCount;
          return <section key={component} className="overflow-hidden rounded-xl border border-border bg-card">
            <header className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-3"><div className="flex items-baseline gap-3"><b className="text-xs">{label}</b><span className="font-mono text-[10px] text-muted-foreground">{component === "Sandbox" ? `${ns || "sandbox namespace"} · ${formatPodCount(sandboxPodCount ?? 0)}` : `${pods.join(", ")} · ${ns}`}</span></div><span className="text-[10px] text-muted-foreground">{component === "buildkit" ? "Deployment · its own namespace" : component === "Sandbox" ? "Kubernetes sandbox" : isTask ? "Job · one pod per run" : "StatefulSet"}</span></header>
            {(component === "clone" || component === "clone-job") && <div className="px-4 pt-3 text-[11px] text-amber-400">ⓘ short-lived; some runs may have no samples</div>}
            {series.map((s, index) => <div key={`${s.container}-${index}`} className="grid grid-cols-1 gap-4 border-b border-border/70 p-4 last:border-b-0 lg:grid-cols-[145px_minmax(0,1fr)_minmax(0,1fr)]">
              <div className="space-y-1 text-[11px]"><b className="font-mono text-xs">{s.container}</b>{showsResourceRequests(component) && <div className="pt-2 text-muted-foreground">requests: CPU {unit(s.requests?.cpuMillicores, formatCPU)} · memory {unit(s.requests?.memoryBytes, formatMemory)}</div>}<div className="text-muted-foreground">limits: CPU {unit(s.limits?.cpuMillicores, formatCPU)} · memory {unit(s.limits?.memoryBytes, formatMemory)}</div></div>
              <MetricsChart kind="cpu" points={s.points || []} runs={isTask ? s.runs : []} limit={s.limits} request={s.requests} range={range} hover={hover} onHover={setHover} collecting={!unavailable} stopped={instance.spec.stopped && component !== "buildkit"}/>
              <MetricsChart kind="mem" points={s.points || []} runs={isTask ? s.runs : []} limit={s.limits} request={s.requests} range={range} hover={hover} onHover={setHover} collecting={!unavailable} stopped={instance.spec.stopped && component !== "buildkit"}/>
            </div>)}
          </section>;
        })}
      </>}
    </div>
  </div>;
}
