#!/usr/bin/env node
// Exercise the built documentation site in Chromium and reject requests that
// escape its origin, including requests issued by frames and workers.
import { createServer } from 'node:http';
import { createReadStream } from 'node:fs';
import { readFile, stat } from 'node:fs/promises';
import { extname, join, resolve, sep } from 'node:path';
import { chromium, devices } from '../web/node_modules/playwright/index.mjs';

const siteDir = resolve(process.argv[2] || 'docs-site');
const legacyShim = process.argv.includes('--legacy-shim');
const pagesMode = process.argv.includes('--pages');
const prefix = pagesMode ? '/agenthive' : '/docs';
const specFile = process.argv[process.argv.indexOf('--spec') + 1];
const root = await stat(siteDir).catch(() => null);
if (!root?.isDirectory()) throw new Error(`docs site directory not found: ${siteDir}`);
const mime = { '.css': 'text/css', '.html': 'text/html', '.js': 'text/javascript', '.json': 'application/json', '.svg': 'image/svg+xml', '.woff2': 'font/woff2' };
const server = createServer(async (req, res) => {
  const pathname = decodeURIComponent(new URL(req.url, 'http://localhost').pathname);
  if (pathname === prefix + '/__worker-test.js') { res.setHeader('Content-Type', 'text/javascript'); res.end("postMessage('worker-ready')"); return; }
  // Minimal OpenAPI spec for the interactive viewer test — the viewer only
  // needs a valid spec to render; route correctness is checked by Go tests.
  if (!pagesMode && pathname === '/api/openapi.json') {
    res.setHeader('Content-Type', 'application/json');
    createReadStream(specFile).pipe(res);
    return;
  }
  if (!pathname.startsWith(prefix + '/')) { res.writeHead(404).end(); return; }
  let rel = pathname.slice((prefix + '/').length) || 'index.html';
  if (rel.endsWith('/')) rel += 'index.html';
  const file = resolve(siteDir, rel);
  if (!file.startsWith(siteDir + sep) && file !== join(siteDir, 'index.html')) { res.writeHead(404).end(); return; }
  try {
    if (!(await stat(file)).isFile()) throw new Error('not a file');
    res.setHeader('Content-Type', mime[extname(file)] || 'application/octet-stream');
    if (legacyShim && extname(file) === '.html') {
      const html = await readFile(file, 'utf8');
      res.end(html.replaceAll('/docs/js/iframe-worker-shim.js?iframe-worker', '//docs/js/iframe-worker-shim.js?iframe-worker'));
    } else {
      createReadStream(file).pipe(res);
    }
  } catch { res.writeHead(404).end(); }
});
await new Promise((resolveListen) => server.listen(0, '127.0.0.1', resolveListen));
const origin = `http://127.0.0.1:${server.address().port}`;
const external = [];
const interceptedExternal = [];
const requested = [];
const errors = [];
const browser = process.env.BROWSER_CDP_URL
  ? await chromium.connectOverCDP(process.env.BROWSER_CDP_URL)
  : await chromium.launch({ headless: true });
try {
  for (const [name, options] of [
    ['desktop', { viewport: { width: 1365, height: 900 } }],
    ['mobile', (() => { const options = { ...devices['iPhone 13'] }; delete options.defaultBrowserType; return options; })()],
  ]) {
    const context = await browser.newContext(options);
    context.on('response', (response) => {
      if (response.status() >= 400) errors.push(`${name}: HTTP ${response.status()} ${response.url()}`);
    });
    // Keep the intentional legacy regression local: observe and intercept its
    // external request before it can leave the browser sidecar.
    if (legacyShim) {
      await context.route('**/*', (route) => {
        if (new URL(route.request().url()).origin !== origin) {
          interceptedExternal.push(route.request().url());
          return route.fulfill({ status: 200, body: '' });
        }
        return route.continue();
      });
    }
    context.on('request', (request) => {
      const url = new URL(request.url());
      requested.push(url.pathname);
      if (url.origin !== origin) external.push(`${name}: ${request.method()} ${request.url()}`);
    });
    const page = await context.newPage();
    page.on('pageerror', (error) => errors.push(`${name}: ${error.message}`));
    page.on('console', (message) => { if (message.type() === 'error') errors.push(`${name}: console ${message.text()}`); });
    try {
      await page.goto(`${origin}${prefix}/`, { waitUntil: legacyShim ? 'domcontentloaded' : 'networkidle' });
    } catch (error) {
      if (!legacyShim) throw error;
    }
    if (legacyShim) {
      await context.close();
      console.log(`${name}: legacy shim generated an external request`);
      continue;
    }
    await page.locator('#__search').evaluate((toggle) => {
      toggle.checked = true;
      toggle.dispatchEvent(new Event('change', { bubbles: true }));
    });
    const searchInput = page.locator('input[data-md-component="search-query"]');
    await searchInput.fill('namespace');
    await searchInput.press('Space');
    await searchInput.press('Backspace');
    try {
      await page.locator('.md-search-result__list').waitFor({ state: 'visible', timeout: 5000 });
    } catch {
      const state = await page.evaluate(() => ({ checked: document.querySelector('#__search')?.checked, query: document.querySelector('[data-md-component="search-query"]')?.value, results: document.querySelector('.md-search-result__list')?.textContent }));
      throw new Error(`${name}: search did not open; browser requests=${JSON.stringify(requested)}, state=${JSON.stringify(state)}, errors=${JSON.stringify(errors)}`);
    }
    await page.waitForFunction(() => document.querySelector('.md-search-result__list')?.textContent?.toLowerCase().includes('namespace'));
    await page.goto(`${origin}${prefix}/api/`, { waitUntil: 'networkidle' });

    // Also load the interactive API reference viewer and verify it loads
    // the bundled Scalar bundle without external requests.
    await page.goto(`${origin}${prefix}/api/reference/`, { waitUntil: 'networkidle', timeout: 15000 });
    const scalarLoaded = await page.evaluate(() => typeof Scalar !== 'undefined');
    if (!scalarLoaded) {
      throw new Error(`${name}: Scalar not loaded on API reference viewer page`);
    }
    await page.getByText('List instances', { exact: false }).first().waitFor({ timeout: 15000 });
    let operationText = await page.locator('.scalar-app').innerText();
    for (const operation of ['List instances', 'Create an instance', 'Get an instance']) {
      if (!operationText.includes(operation)) throw new Error(`${name}: viewer missing API operation ${operation}`);
    }
    await page.getByText('List instances', { exact: false }).first().click();
    await page.waitForTimeout(300);
    operationText = await page.locator('.scalar-app').innerText();
    const testRequestButton = page.getByRole('button', { name: /test request/i });
    if (pagesMode && await testRequestButton.count()) throw new Error(`${name}: Pages viewer exposes try-it controls`);
    if (!pagesMode && !(await testRequestButton.count())) throw new Error(`${name}: built-in viewer lost same-origin try-it controls`);
    const specPath = pagesMode ? `${prefix}/api/openapi.json` : '/api/openapi.json';
    if (!requested.includes(specPath)) throw new Error(`${name}: expected OpenAPI spec request ${specPath}, got ${requested.join(', ')}`);
    for (const path of [`${prefix}/js/scalar.standalone.js`, `${prefix}/js/scalar.style.css`]) {
      if (!requested.includes(path)) throw new Error(`${name}: expected bundled asset request ${path}`);
    }

    // Verify external-service controls (Share, Deploy API, Ask AI, Scalar links) are absent or inert.
    const externalControls = await page.evaluate(() => {
      const body = document.body.textContent || '';
      const found = [];
      // Check for Scalar-branded external action text.
      const patterns = [
        'Share', 'Deploy API', 'Ask AI', 'Ask AI Agent',
      ];
      // Look for buttons/links with these labels that could transmit data.
      const buttons = Array.from(document.querySelectorAll('button, a, [role="button"]'));
      for (const btn of buttons) {
        const text = (btn.textContent || '').trim().toLowerCase();
        if (text.includes('share') || text.includes('deploy') || text.includes('ask ai')) {
          found.push(btn.outerHTML.slice(0, 200));
        }
      }
      return found;
    });
    if (externalControls.length > 0) {
      throw new Error(`${name}: viewer contains external-service controls:\n${externalControls.join('\n')}`);
    }
    if (!legacyShim) {
      const workerMessage = page.evaluate((workerPath) => new Promise((resolveMessage, rejectMessage) => {
        if (!window.IFrameWorker) return rejectMessage(new Error('local iframe worker shim was not loaded'));
        const worker = new window.IFrameWorker(workerPath);
        const timeout = setTimeout(() => rejectMessage(new Error('iframe worker did not respond')), 5000);
        worker.onmessage = (event) => { clearTimeout(timeout); worker.terminate(); resolveMessage(event.data); };
        worker.onerror = rejectMessage;
      }), `${prefix}/__worker-test.js`);
      if (await workerMessage !== 'worker-ready') throw new Error(`${name}: iframe worker returned an unexpected message`);
    }
    await context.close();
    console.log(`${name}: docs navigation, search, named operations, spec request, and viewer controls passed (${pagesMode ? 'Pages prefix' : 'built-in'})`);
  }
} finally {
  await browser.close();
  await new Promise((resolveClose) => server.close(resolveClose));
}
if (legacyShim) {
  if (!interceptedExternal.some((request) => request.includes('http://docs/js/iframe-worker-shim.js?iframe-worker'))) {
    throw new Error(`legacy shim did not produce its expected external request; intercepted=${interceptedExternal.map((url) => new URL(url).pathname).join(', ')}`);
  }
  console.log('legacy protocol-relative shim reproduced an external request (aborted by test)');
} else if (external.length) {
  throw new Error(`external browser requests detected:\n${external.join('\n')}`);
}
if (errors.length) throw new Error(`browser errors detected:\n${errors.join('\n')}`);
if (legacyShim) {
  if (requested.includes('/docs/js/iframe-worker-shim.js')) throw new Error('legacy shim unexpectedly requested the local worker shim');
} else {
  for (const path of [`${prefix}/js/iframe-worker-shim.js`, `${prefix}/__worker-test.js`]) {
    if (!requested.includes(path)) throw new Error(`browser never requested ${path}`);
  }
}
if (!legacyShim) console.log('local iframe worker shim executed; no external requests or uncaught page errors');
