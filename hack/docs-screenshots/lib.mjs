// Helpers for capture.mjs: a Playwright browser, one context per demo user,
// masking, and a guard that refuses to save a screenshot showing anything
// that looks like a real hostname.
import { chromium } from "../../web/node_modules/playwright/index.mjs";
import { mkdirSync } from "node:fs";
import { dirname } from "node:path";

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
export const VIEWPORT = { width: 1440, height: 900 };

// Replace real values with demo ones in what the page shows. Pairs come
// from the environment so the script itself holds nothing real.
export function maskPairs() {
  const pairs = [];
  // Demo image fixtures never need to publish a registry path.
  for (const path of [
    "registry.example.com/team/claude-code",
    "registry.example.com/team/codex-cli",
    "registry.example.com/team/agent-tools-extended",
    "registry.example.com/team/agent-tools",
    "registry.example.com/team/pi-agent",
    `registry.example.com/agent-images/claude@sha256:${"a".repeat(64)}`,
  ]) pairs.push([path, "example image"]);
  pairs.push(["registry.example.com", "example registry"]);
  pairs.push(["ghcr.io/anomalyco/opencode", "example image"]);
  if (process.env.LLM_BASE_URL) pairs.push([process.env.LLM_BASE_URL, "https://llm-gateway.example.com/v1"]);
  if (process.env.DEMO_REPO_URL) pairs.push([process.env.DEMO_REPO_URL, "git@github.com:example-org/web-app.git"]);
  for (const p of (process.env.MASK || "").split(",").filter(Boolean)) {
    const [from, to] = p.split("=");
    pairs.push([from, to || "example.com"]);
  }
  return pairs;
}
// A screenshot is refused if the page still matches this (set FORBID to a
// regex source naming your internal domains, registries and IPs).
const forbid = new RegExp(process.env.FORBID || "(?!)", "i");

export async function startBrowser() {
  const browser = process.env.BROWSER_CDP_URL
    ? await chromium.connectOverCDP(process.env.BROWSER_CDP_URL)
    : await chromium.launch();
  return browser;
}

export async function newUserPage(browser, baseURL, user, password) {
  const context = await browser.newContext({ viewport: VIEWPORT, baseURL, reducedMotion: "reduce", colorScheme: "dark" });
  const page = await context.newPage();
  page.errors = [];
  page.on("pageerror", (e) => page.errors.push(e.message));
  page.on("console", (m) => { if (m.type() === "error" && !/401|Unauthorized/.test(m.text())) page.errors.push(m.text()); });
  await page.goto("/");
  if (user) {
    await page.locator("input:not([type=password])").first().fill(user);
    await page.locator("input[type=password]").fill(password);
    await page.keyboard.press("Enter");
    await page.getByRole("button", { name: "New instance" }).waitFor({ timeout: 15000 });
  }
  return page;
}

export async function mask(page) {
  const pairs = maskPairs();
  const forbidden = process.env.FORBID ? new RegExp(process.env.FORBID, "gi") : null;
  await page.evaluate((pairs) => {
    const swap = (s) => pairs.reduce((acc, [a, b]) => acc.split(a).join(b), s)
      .replace(/ghcr\.io\/vadimzharov\/[^\s"'<>]+/g, "example image");
    const roots = [document, ...[...document.querySelectorAll("iframe")].map((f) => { try { return f.contentDocument; } catch { return null; } }).filter(Boolean)];
    for (const root of roots) {
      const w = root.createTreeWalker(root.body || root, NodeFilter.SHOW_TEXT);
      let n; while ((n = w.nextNode())) { const v = swap(n.nodeValue); if (v !== n.nodeValue) n.nodeValue = v; }
      root.querySelectorAll("input, textarea").forEach((i) => { const v = swap(i.value); if (v !== i.value) i.value = v; });
      root.querySelectorAll("[title]").forEach((e) => e.setAttribute("title", swap(e.getAttribute("title"))));
    }
  }, pairs);
  if (forbidden) {
    await page.evaluate((pattern) => {
      const re = new RegExp(pattern, "gi");
      const swap = (s) => s.replace(re, "example.com");
      const roots = [document, ...[...document.querySelectorAll("iframe")].map((f) => { try { return f.contentDocument; } catch { return null; } }).filter(Boolean)];
      for (const root of roots) {
        const w = root.createTreeWalker(root.body || root, NodeFilter.SHOW_TEXT);
        let n; while ((n = w.nextNode())) { const v = swap(n.nodeValue); if (v !== n.nodeValue) n.nodeValue = v; }
        root.querySelectorAll("input, textarea").forEach((i) => { const v = swap(i.value); if (v !== i.value) i.value = v; });
        root.querySelectorAll("[title]").forEach((e) => e.setAttribute("title", swap(e.getAttribute("title"))));
      }
    }, forbidden.source);
  }
}

export async function guard(page, file) {
  const text = await page.evaluate(() => {
    const parts = [document.body.innerText];
    document.querySelectorAll("input, textarea").forEach((i) => parts.push(i.value));
    document.querySelectorAll("iframe").forEach((f) => { try { parts.push(f.contentDocument.body.innerText); } catch {} });
    return parts.join("\n");
  });
  const m = text.match(forbid);
  if (m) throw new Error(`${file}: refusing to save, page shows "${m[0]}"`);
}

// shoot(page, file, { clip | locator | fullPage })
export async function shoot(page, file, opts = {}) {
  await mask(page);
  await guard(page, file);
  mkdirSync(dirname(file), { recursive: true });
  const o = { path: file, animations: "disabled" };
  if (opts.locator) {
    const box = await opts.locator.boundingBox();
    const pad = opts.pad ?? 8;
    o.clip = { x: Math.max(0, box.x - pad), y: Math.max(0, box.y - pad), width: box.width + 2 * pad, height: box.height + 2 * pad };
  } else if (opts.clip) o.clip = opts.clip;
  if (opts.fullPage) o.fullPage = true;
  await page.screenshot(o);
  console.log("saved", file);
}

export async function openAgent(page, name, tab) {
  await page.goto("/");
  // The sidebar lists every agent, whichever view (Table or Hive) the page is in.
  await page.locator("aside, nav").getByText(name, { exact: true }).first().click();
  await page.waitForTimeout(2500);
  if (tab) { await page.getByRole("button", { name: tab, exact: true }).first().click(); await page.waitForTimeout(1500); }
}

export const dialog = (page) => page.locator("[role=dialog]").last();

// The create dialog's step buttons read "<n>Label..."; click by label.
export async function step(page, label) {
  await dialog(page).locator("button", { hasText: label }).first().click();
  await page.waitForTimeout(700);
}
