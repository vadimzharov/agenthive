import { test } from "node:test";
import assert from "node:assert/strict";
import { transformWithOxc } from "vite";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { pathToFileURL } from "node:url";
import { readFile, rm, writeFile } from "node:fs/promises";
import { initialMetricsRange } from "../../lib/metrics.js";

let cachedMetricsTab = null;
async function loadMetricsTab() {
  if (cachedMetricsTab) return cachedMetricsTab;
  // Its own copy of the chart: MetricsChart.test.js writes and deletes
  // .MetricsChart.test-tmp.mjs, and the two files run in parallel.
  const chartBundle = new URL("./.MetricsTab-chart.test-tmp.mjs", import.meta.url);
  const tabBundle = new URL("./.MetricsTab.test-tmp.mjs", import.meta.url);
  const chartSource = await readFile(new URL("./MetricsChart.jsx", import.meta.url), "utf8");
  const chartTransformed = await transformWithOxc(chartSource, "MetricsChart.jsx", { lang: "jsx", jsx: { runtime: "automatic" } });
  await writeFile(chartBundle, chartTransformed.code);
  const tabSource = await readFile(new URL("./MetricsTab.jsx", import.meta.url), "utf8");
  const tabTransformed = await transformWithOxc(tabSource, "MetricsTab.jsx", { lang: "jsx", jsx: { runtime: "automatic" } });
  const tabCode = tabTransformed.code.replace('./MetricsChart.jsx', './.MetricsTab-chart.test-tmp.mjs');
  await writeFile(tabBundle, tabCode);
  const mod = await import(`${pathToFileURL(tabBundle.pathname).href}?test=${Date.now()}`);
  cachedMetricsTab = mod;
  process.on("exit", async () => { await rm(chartBundle, { force: true }); await rm(tabBundle, { force: true }); });
  return mod;
}

const baseInstance = { spec: { id: "test-agent", mode: "persistent", namespace: "hive-test-agent" }, taskStatus: undefined };
const baseStatus = { enabled: true, available: true, source: "metrics-server", interval: "1m", retention: "7d" };

test("no Collecting since banner in any state", async () => {
  const { MetricsTab } = await loadMetricsTab();
  const html = renderToStaticMarkup(React.createElement(MetricsTab, { instance: baseInstance, status: baseStatus }));
  assert.ok(!html.includes("Collecting since"), "Collecting since banner must not appear");
});

test("empty state shows just-turned-on text when collecting is true", async () => {
  const { MetricsTab } = await loadMetricsTab();
  const html = renderToStaticMarkup(React.createElement(MetricsTab, {
    instance: baseInstance,
    status: { ...baseStatus, collecting: true },
  }));
  assert.ok(html.includes("Metrics were just turned on; the first sample arrives within a minute."),
    "should show just-turned-on empty state when collecting");
});

test("empty state shows normal text when collecting is false", async () => {
  const { MetricsTab } = await loadMetricsTab();
  const html = renderToStaticMarkup(React.createElement(MetricsTab, {
    instance: baseInstance,
    status: baseStatus,
  }));
  assert.ok(html.includes("No metrics have been collected for this agent yet."),
    "should show normal empty state when not collecting");
});

// Unit tests for initialMetricsRange (pure helper, no component needed)
test("initialMetricsRange: finished task → 7d", () => {
  assert.strictEqual(initialMetricsRange({ finished: true }), "7d");
});

test("initialMetricsRange: first sample 10 min ago → 1h", () => {
  const now = Date.now();
  const tenMinAgo = new Date(now - 10 * 60 * 1000).toISOString();
  assert.strictEqual(initialMetricsRange({ finished: false, firstSampleAt: tenMinAgo, now }), "1h");
});

test("initialMetricsRange: first sample 3 hours ago → null (keep default)", () => {
  const now = Date.now();
  const threeHoursAgo = new Date(now - 3 * 3600 * 1000).toISOString();
  assert.strictEqual(initialMetricsRange({ finished: false, firstSampleAt: threeHoursAgo, now }), null);
});

test("initialMetricsRange: no samples → null (keep default)", () => {
  assert.strictEqual(initialMetricsRange({ finished: false, firstSampleAt: null }), null);
});
