#!/usr/bin/env node
// Exercise the built documentation site in Chromium and reject requests that
// escape its origin, including requests issued by frames and workers.
import { createServer } from 'node:http';
import { createReadStream } from 'node:fs';
import { stat } from 'node:fs/promises';
import { extname, join, resolve, sep } from 'node:path';
import { chromium, devices } from '../web/node_modules/playwright/index.mjs';

const siteDir = resolve(process.argv[2] || 'docs-site');
const root = await stat(siteDir).catch(() => null);
if (!root?.isDirectory()) throw new Error(`docs site directory not found: ${siteDir}`);
const mime = { '.css': 'text/css', '.html': 'text/html', '.js': 'text/javascript', '.json': 'application/json', '.svg': 'image/svg+xml', '.woff2': 'font/woff2' };
const server = createServer(async (req, res) => {
  const pathname = decodeURIComponent(new URL(req.url, 'http://localhost').pathname);
  if (pathname === '/docs/__worker-test.js') { res.setHeader('Content-Type', 'text/javascript'); res.end("postMessage('worker-ready')"); return; }
  if (!pathname.startsWith('/docs/')) { res.writeHead(404).end(); return; }
  let rel = pathname.slice('/docs/'.length) || 'index.html';
  if (rel.endsWith('/')) rel += 'index.html';
  const file = resolve(siteDir, rel);
  if (!file.startsWith(siteDir + sep) && file !== join(siteDir, 'index.html')) { res.writeHead(404).end(); return; }
  try {
    if (!(await stat(file)).isFile()) throw new Error('not a file');
    res.setHeader('Content-Type', mime[extname(file)] || 'application/octet-stream');
    createReadStream(file).pipe(res);
  } catch { res.writeHead(404).end(); }
});
await new Promise((resolveListen) => server.listen(0, '127.0.0.1', resolveListen));
const origin = `http://127.0.0.1:${server.address().port}`;
const external = [];
const requested = [];
const errors = [];
const browser = await chromium.launch({ headless: true });
try {
  for (const [name, options] of [
    ['desktop', { viewport: { width: 1365, height: 900 } }],
    ['mobile', (() => { const options = { ...devices['iPhone 13'] }; delete options.defaultBrowserType; return options; })()],
  ]) {
    const context = await browser.newContext(options);
    context.on('request', (request) => {
      const url = new URL(request.url());
      requested.push(url.pathname);
      if (url.origin !== origin) external.push(`${name}: ${request.method()} ${request.url()}`);
    });
    const page = await context.newPage();
    page.on('pageerror', (error) => errors.push(`${name}: ${error.message}`));
    await page.goto(`${origin}/docs/`, { waitUntil: 'networkidle' });
    await page.locator('label[for="__search"]').click();
    const searchInput = page.locator('input[data-md-component="search-query"]');
    await searchInput.fill('namespace');
    await page.locator('.md-search-result__list').waitFor({ state: 'visible' });
    await page.waitForFunction(() => document.querySelector('.md-search-result__list')?.textContent?.toLowerCase().includes('namespace'));
    await page.goto(`${origin}/docs/api/`, { waitUntil: 'networkidle' });
    const workerMessage = page.evaluate(() => new Promise((resolveMessage, rejectMessage) => {
      if (!window.IFrameWorker) return rejectMessage(new Error('local iframe worker shim was not loaded'));
      const worker = new window.IFrameWorker('/docs/__worker-test.js');
      const timeout = setTimeout(() => rejectMessage(new Error('iframe worker did not respond')), 5000);
      worker.onmessage = (event) => { clearTimeout(timeout); worker.terminate(); resolveMessage(event.data); };
      worker.onerror = rejectMessage;
    }));
    if (await workerMessage !== 'worker-ready') throw new Error(`${name}: iframe worker returned an unexpected message`);
    await context.close();
    console.log(`${name}: docs navigation and interactive search passed`);
  }
} finally {
  await browser.close();
  await new Promise((resolveClose) => server.close(resolveClose));
}
if (external.length) throw new Error(`external browser requests detected:\n${external.join('\n')}`);
if (errors.length) throw new Error(`browser errors detected:\n${errors.join('\n')}`);
for (const path of ['/docs/js/iframe-worker-shim.js', '/docs/__worker-test.js']) {
  if (!requested.includes(path)) throw new Error(`browser never requested ${path}`);
}
console.log('local iframe worker shim executed; no external requests or uncaught page errors');
