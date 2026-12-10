import { test } from "node:test";
import assert from "node:assert/strict";
import { transformWithOxc } from "vite";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { pathToFileURL } from "node:url";
import { readFile, rm, writeFile } from "node:fs/promises";

test("chart headers and limits format raw CPU and memory samples", async () => {
  const bundle = new URL("./.MetricsChart.test-tmp.mjs", import.meta.url);
  try {
    const source = await readFile(new URL("./MetricsChart.jsx", import.meta.url), "utf8");
    const transformed = await transformWithOxc(source, "MetricsChart.jsx", { lang: "jsx", jsx: { runtime: "automatic" } });
    await writeFile(bundle, transformed.code);
    const { MetricsChart } = await import(`${pathToFileURL(bundle.pathname).href}?test=${Date.now()}`);
    const common = { points: [{ t: new Date().toISOString(), cpuMillicores: 120, memoryBytes: 150 * 1048576 }], range: "1h", onHover() {}, collecting: true };
    const cpu = renderToStaticMarkup(React.createElement(MetricsChart, { ...common, kind: "cpu", limit: { cpuMillicores: 500 }, request: { cpuMillicores: 100 } }));
    assert.match(cpu, />now<\/span> <b>120m CPU/);
    const preciseTicks = renderToStaticMarkup(React.createElement(MetricsChart, { ...common, kind: "cpu", limit: { cpuMillicores: 125 } }));
    assert.match(preciseTicks, />0\.125<\/text>/);
    const memory = renderToStaticMarkup(React.createElement(MetricsChart, { ...common, kind: "mem", limit: { memoryBytes: 2 * 1073741824 }, request: { memoryBytes: 1048576 } }));
    assert.match(memory, />now<\/span> <b>150 MiB/);
    assert.match(memory, /limit 2\.00 GiB/);
  } finally {
    await rm(bundle, { force: true });
  }
});
