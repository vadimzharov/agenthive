// cdpshot.mjs -- zero-dependency screenshot + console-error check against
// the in-pod Chromium (issue #61). Needs only Node >= 22 (built-in fetch
// and WebSocket); no npm install.
//
// usage: node cdpshot.mjs <url> [out.png] [width] [height]
//   e.g. node cdpshot.mjs http://localhost:8765/index.html desktop.png 1280 800
//        node cdpshot.mjs http://localhost:8765/index.html mobile.png 390 844
//
// Opens its OWN tab, sets the viewport (width <= 480 also turns on mobile
// emulation), waits for load, collects console errors/warnings, uncaught
// exceptions and failed resource loads, saves a full-page PNG, prints the
// page title + start of its text, then closes only its own tab -- never
// the browser, which a human may be watching. Exit code 1 if navigation
// itself failed or the run timed out; console errors are reported but
// don't change the exit code (judge them yourself).
import { writeFileSync } from "node:fs";

const [url, out = "shot.png", w = "1280", h = "800"] = process.argv.slice(2);
const base = (process.env.BROWSER_CDP_URL || "").replace(/\/$/, "");
if (!url) {
  console.error("usage: node cdpshot.mjs <url> [out.png] [width] [height]");
  process.exit(2);
}
if (!base) {
  console.error("BROWSER_CDP_URL is not set -- the browser capability isn't enabled here.");
  process.exit(2);
}
if (url.startsWith("file:")) {
  console.error("file:// can't work: the browser container doesn't share this filesystem.\n" +
    "Serve the directory instead, e.g. `python3 -m http.server 8765 --bind 127.0.0.1 &`,\n" +
    "then pass http://localhost:8765/<file>.");
  process.exit(2);
}
const width = +w, height = +h, mobile = width <= 480;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const target = await (await fetch(`${base}/json/new?about:blank`, { method: "PUT" })).json();
const ws = new WebSocket(target.webSocketDebuggerUrl);
let nextId = 0;
const pending = {};
const errs = [];
let loaded = null;
const loadFired = new Promise((r) => (loaded = r));

ws.onmessage = (m) => {
  const d = JSON.parse(m.data);
  if (d.id && pending[d.id]) { pending[d.id](d); delete pending[d.id]; }
  const p = d.params;
  if (d.method === "Page.loadEventFired") loaded();
  if (d.method === "Runtime.consoleAPICalled" && ["error", "warning", "assert"].includes(p.type))
    errs.push(`[console.${p.type}] ` + p.args.map((a) => a.value ?? a.description).join(" "));
  if (d.method === "Runtime.exceptionThrown")
    errs.push("[exception] " + (p.exceptionDetails.exception?.description ?? p.exceptionDetails.text));
  if (d.method === "Log.entryAdded" && p.entry.level === "error")
    errs.push("[log] " + p.entry.text + " " + (p.entry.url || ""));
};
const send = (method, params = {}) =>
  new Promise((r) => { const i = ++nextId; pending[i] = r; ws.send(JSON.stringify({ id: i, method, params })); });

let code = 0;
const watchdog = setTimeout(async () => {
  console.error("timed out after 45s");
  try { await fetch(`${base}/json/close/${target.id}`); } finally { process.exit(1); }
}, 45000);

try {
  await new Promise((r, j) => { ws.onopen = r; ws.onerror = () => j(new Error("CDP websocket failed")); });
  await send("Page.enable"); await send("Runtime.enable"); await send("Log.enable");
  await send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: 1, mobile });
  const nav = await send("Page.navigate", { url });
  if (nav.result?.errorText) { errs.push("[navigate] " + nav.result.errorText); code = 1; }
  else await Promise.race([loadFired, sleep(15000)]);
  await sleep(800); // let late JS/layout/fonts settle
  const txt = await send("Runtime.evaluate", {
    expression: "document.title + ' | ' + (document.body?.innerText ?? '').replace(/\\s+/g, ' ').slice(0, 120)",
    returnByValue: true,
  });
  // Full page: clip to the content size, not just the viewport.
  const m = (await send("Page.getLayoutMetrics")).result;
  const size = m.cssContentSize || m.contentSize;
  if (Math.ceil(size.width) > width + 1)
    errs.push(`[layout] page is ${Math.ceil(size.width)}px wide in a ${width}px viewport -- horizontal overflow` +
      (mobile ? ', or no <meta name="viewport" content="width=device-width, initial-scale=1">' : ""));
  const shot = await send("Page.captureScreenshot", {
    format: "png",
    captureBeyondViewport: true,
    clip: { x: 0, y: 0, width: Math.max(width, Math.ceil(size.width)), height: Math.max(height, Math.ceil(size.height)), scale: 1 },
  });
  writeFileSync(out, Buffer.from(shot.result.data, "base64"));
  console.log("text:", txt.result?.result?.value);
  console.log(errs.length ? errs.join("\n") : "no console errors");
  console.log(`saved ${out} (${width}x${height}${mobile ? ", mobile" : ""})`);
} catch (e) {
  console.error("error:", e.message);
  code = 1;
} finally {
  clearTimeout(watchdog);
  try { ws.close(); } catch {}
  await fetch(`${base}/json/close/${target.id}`).catch(() => {}); // only our tab, never the browser
}
process.exit(code);
