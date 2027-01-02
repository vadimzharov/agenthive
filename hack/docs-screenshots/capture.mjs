#!/usr/bin/env node
// Capture the documentation screenshots from a demo install seeded with
// seed.sh. See README.md in this directory for the whole procedure.
//
//   node hack/docs-screenshots/capture.mjs <phase> [shot-name ...]
//
// Phases follow the seed steps: "none" (auth.mode=none), then "local",
// "unshared" (after `seed.sh unshare`), "deleted" (after `seed.sh
// delete-old-key`), "skill-edited" (after `seed.sh edit-skill`) and
// "access" (after `seed.sh access`). "tags" runs in auth.mode=none after
// `seed.sh tags` and also shoots the Network page's Ingress card.
// "proxy" runs in auth.mode=none with the egress proxy installed.
// With shot names, only those shots of the phase run.
import { startBrowser, newUserPage, shoot, openAgent, dialog, step, sleep, VIEWPORT } from "./lib.mjs";

const BASE = process.env.AH_URL || "http://localhost:8090";
const OUT = process.env.OUT_DIR || new URL("../../docs/images/", import.meta.url).pathname;
const PW = process.env.DEMO_PASSWORD;
const ADMIN_PW = process.env.ADMIN_PASSWORD;
const img = (n) => `${OUT}${n}.png`;

const shots = { none: {}, tags: {}, local: {}, webhooks: {}, images: {}, tasks: {}, "tasks-done": {}, unshared: {}, deleted: {}, "skill-edited": {}, access: {}, templates: {}, proxy: {} };
const def = (phase, user, name, fn) => { shots[phase][name] = { user, fn }; };

// ---------------------------------------------------------------- none
def("none", null, "10-none-mode", async (p) => {
  await p.goto("/"); await sleep(2000);
  await shoot(p, img("10-none-mode"));
});

// The Harness Agents tab with the built-in definitions and the claude one open
// (#800). Needs no seed data, so it runs in the none phase.
def("local", "admin", "harness-agents", async (p) => {
  await nav(p, "Harness");
  await p.locator("main").getByRole("button", { name: "Agents", exact: true }).first().click(); await sleep(1500);
  await p.locator("main").getByRole("button", { name: /Claude Code/ }).first().click(); await sleep(1500);
  await shoot(p, img("harness-agents"));
});

// ---------------------------------------------------------------- tags (auth.mode=none, after `seed.sh tags`)
const tile = (p, title) => p.locator("h3", { hasText: new RegExp(`^${title}$`) }).locator("xpath=ancestor::div[contains(@class,'overflow-hidden')][1]");
const settingsGroup = async (p, group) => {
  await p.goto(`/settings/${group}`);
  // Sandbox permissions lists permission sets instead of setting cards.
  await p.locator("[data-setting-card]").or(p.getByText("gateway-routes")).first().waitFor({ state: "visible" });
  await sleep(1000);
};
const api = async (p, method, path, body) => p.evaluate(async ([m, u, b]) => {
  const r = await fetch(u, { method: m, headers: { "Content-Type": "application/json" }, body: b ? JSON.stringify(b) : undefined });
  const text = await r.text();
  if (!r.ok) throw new Error(`${m} ${u}: ${r.status} ${text}`);
  return text ? JSON.parse(text) : null;
}, [method, path, body]);
const createScreenshotWebhooks = async (p) => {
  const agents = await api(p, "GET", "/api/instances");
  const agent = agents.find((item) => item.spec.name === "web-app");
  if (!agent) throw new Error("demo agent web-app is missing");
  const specs = [
    ["docs-review", "Review a pull request", "Review the pull request and report actionable findings."],
    ["issue-summary", "Summarize an issue", "Summarize the issue and list its open questions."],
    ["deploy-alert", "Investigate a deployment alert", "Check the alert and report likely causes."],
  ];
  const created = [];
  try {
    for (const [name, description, prompt] of specs) {
      const webhook = await api(p, "POST", "/api/webhooks", {
        name, description, enabled: true,
        auth: { type: "hmac-sha256", header: "X-Hub-Signature-256", prefix: "sha256=", encoding: "hex" },
        prompt, target: { agent: { id: agent.spec.id, timeoutSeconds: 3600 } },
        maxPerHour: 20, secret: "example-only-webhook-secret",
      });
      created.push(webhook.id);
    }
    return created;
  } catch (error) {
    for (const id of created) await api(p, "DELETE", `/api/webhooks/${id}`);
    throw error;
  }
};
const removeScreenshotWebhooks = async (p, ids) => {
  for (const id of ids) await api(p, "DELETE", `/api/webhooks/${id}`);
};
def("local", "admin", "network-ingress", async (p) => {
  // A namespace selector shows the configured ingress peer without warnings.
  await p.goto("/");
  const before = await api(p, "GET", "/api/settings/network-policy");
  await api(p, "PUT", "/api/settings/network-policy", {
    mode: "restricted",
    ingressFrom: [{ namespaceSelector: { matchLabels: { "kubernetes.io/metadata.name": "ingress" } } }],
  });
  try {
    await p.goto("/network");
    const t = p.locator("h3").filter({ hasText: /^Ingress\b/ }).locator("xpath=ancestor::div[contains(@class,'overflow-hidden')][1]");
    await t.scrollIntoViewIfNeeded(); await sleep(800);
    await shoot(p, img("network-ingress"), { locator: t });
  } finally {
    await api(p, "PUT", "/api/settings/network-policy", { mode: before.mode, ingressFrom: before.ingressFrom || [] });
  }
});
def("local", "admin", "agents-tag-filter", async (p) => {
  await p.goto("/?"); await sleep(2500);
  const bar = p.getByRole("region", { name: "Filter agents" });
  await bar.getByRole("button", { name: "All tags", exact: true }).click(); await sleep(500);
  await p.getByRole("option", { name: /team:payments/ }).first().click(); await sleep(1500);
  await shoot(p, img("agents-tag-filter"));
  await bar.getByRole("button", { name: "Clear filters" }).click(); await sleep(800);
});
def("tags", null, "agent-page-tags", async (p) => {
  // Tags are on the Status tab since #1213.
  await openAgent(p, "web-app", "Status");
  await shoot(p, img("agent-page-tags"), { clip: { x: SIDEBAR, y: 0, width: VIEWPORT.width - SIDEBAR, height: 300 } });
});

// v0.8.5 screenshots for the Images sidebar icon and agent image overrides.
def("local", "admin", "harness-image-override", async (p) => {
  const old = await api(p, "GET", "/api/agent-image-overrides");
  try {
    await api(p, "PUT", "/api/agent-image-overrides/claude", {
      reference: `registry.example.com/agent-images/claude@sha256:${"a".repeat(64)}`,
    });
    await harness(p, "Agents");
    await p.locator("main").getByRole("button", { name: /Claude Code/ }).first().click(); await sleep(1500);
    await shoot(p, img("harness-image-override"));
  } finally {
    if (old.claude) await api(p, "PUT", "/api/agent-image-overrides/claude", old.claude);
    else await api(p, "DELETE", "/api/agent-image-overrides/claude");
  }
});

// Screenshots for the v0.8.5 Images page and recipe editor. The edited line
// is local browser state only; no recipe is saved.
const imageDemo = async (p) => {
  const target = await api(p, "GET", "/api/settings/image-build-target");
  await api(p, "PUT", "/api/settings/image-build-target", {
    registry: "registry.example.com/team", credential: "",
  });
  return async () => api(p, "PUT", "/api/settings/image-build-target", target);
};
def("images", "admin", "images-recipes", async (p) => {
  const restoreTarget = await imageDemo(p);
  try {
    await nav(p, "Images");
    await p.getByRole("tab", { name: "Recipes" }).click(); await sleep(1200);
    await shoot(p, img("images-recipes"));
  } finally { await restoreTarget(); }
});
def("images", "admin", "images-recipe-editor", async (p) => {
  const restoreTarget = await imageDemo(p);
  try {
    await nav(p, "Images");
    await p.getByRole("tab", { name: "Recipes" }).click(); await sleep(1200);
    await p.getByRole("button", { name: /full-agent-tools/ }).first().click(); await sleep(1000);
    const editor = p.locator("textarea").first();
    const dockerfile = await editor.inputValue();
    await editor.fill(`${dockerfile}\n# Example customization\nRUN echo ready`); await sleep(500);
    await shoot(p, img("images-recipe-editor"));
  } finally { await restoreTarget(); }
});
def("images", "admin", "images-build-target", async (p) => {
  const before = await api(p, "GET", "/api/settings/image-build-target");
  const credential = (await api(p, "GET", "/api/credentials")).find((item) => item.name === "demo-registry-demo");
  if (!credential) throw new Error("demo registry credential is missing");
  try {
    await api(p, "PUT", "/api/settings/image-build-target", {
      registry: "registry.example.com/team", credential: credential.id,
    });
    await nav(p, "Images");
    await p.getByRole("tab", { name: "Build target" }).click(); await sleep(1000);
    await shoot(p, img("images-build-target"));
  } finally {
    await api(p, "PUT", "/api/settings/image-build-target", before);
  }
});
def("images", null, "images-build-page", async (p) => {
  const fixture = {
    id: "docs-fixture-build", recipe: "full-agent-tools", tag: "example", status: "Succeeded",
    startedBy: "admin", startedAt: "2026-01-12T10:00:00Z", finishedAt: "2026-01-12T10:00:32Z",
    jobName: "docs-fixture-build",
    reference: `registry.example.com/team/full-agent-tools:example@sha256:${"a".repeat(64)}`,
  };
  await p.route("**/api/images/builds**", async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    if (path === "/api/images/builds") return route.fulfill({ json: [fixture] });
    if (path === `/api/images/builds/${fixture.id}`) return route.fulfill({ json: fixture });
    if (path === `/api/images/builds/${fixture.id}/logs`) {
      return route.fulfill({ contentType: "text/plain", body: "#1 [internal] load build definition\n#1 DONE\n#2 exporting layers\n#2 pushing layers\n#2 DONE\n" });
    }
    return route.continue();
  });
  await nav(p, "Images");
  await p.getByRole("tab", { name: "Builds" }).click();
  await p.getByRole("button", { name: "full-agent-tools", exact: true }).waitFor({ state: "visible", timeout: 10000 });
  await p.getByRole("button", { name: "full-agent-tools", exact: true }).click(); await sleep(1200);
  await shoot(p, img("images-build-page"));
});

// ---------------------------------------------------------------- local
const home = async (p) => { await p.goto("/"); await sleep(2500); };
const ownerFilter = async (p, label) => { await p.getByLabel("Filter by owner").selectOption({ label: label === "bob" ? "local:bob" : label }); await sleep(1500); };
const hiveView = async (p) => { await p.getByRole("button", { name: "Hive", exact: true }).click(); await sleep(2000); await p.getByRole("button", { name: "Fit to view" }).click(); await sleep(1500); };
const nav = async (p, name) => { await p.goto("/"); await p.locator("aside, nav").getByText(name, { exact: true }).first().click(); await sleep(2500); };
const SIDEBAR = 224;
const top = () => ({ x: SIDEBAR, y: 0, width: VIEWPORT.width - SIDEBAR, height: 140 });

def("local", "anon", "login", async (p) => { await home(p); await shoot(p, img("login"), { clip: { x: (VIEWPORT.width - 600) / 2, y: 120, width: 600, height: 400 } }); });
def("tags", null, "agents", async (p) => { await home(p); await shoot(p, img("agents")); });
def("local", "alice", "alice-agents", async (p) => { await home(p); await shoot(p, img("alice-agents")); });
const tableView = async (p) => { await p.getByRole("button", { name: "Table", exact: true }).click(); await sleep(1000); };
def("tags", null, "agents-task-starting", async (p) => {
  await home(p); await tableView(p);
  const row = p.locator("main table tbody tr").filter({ hasText: "starting-task-1209" });
  await row.waitFor({ state: "visible", timeout: 10000 });
  await shoot(p, img("agents-task-starting"));
});
def("local", "alice", "hive", async (p) => { await home(p); await hiveView(p); await shoot(p, img("hive")); await tableView(p); });
def("local", "admin", "admin-table", async (p) => { await home(p); await shoot(p, img("admin-table")); });
def("local", "admin", "admin-filter-mine-empty", async (p) => { await home(p); await ownerFilter(p, "Mine"); await shoot(p, img("admin-filter-mine-empty")); await p.getByLabel("Filter by owner").selectOption({ index: 0 }); await sleep(800); });
def("local", "admin", "admin-hive-filter-bob", async (p) => {
  await home(p); await ownerFilter(p, "bob"); await hiveView(p); await shoot(p, img("admin-hive-filter-bob"));
  await tableView(p); await p.getByLabel("Filter by owner").selectOption({ index: 0 }); await sleep(800);
});
def("local", "alice", "credentials", async (p) => { await nav(p, "Credentials"); await shoot(p, img("credentials")); });
def("local", "alice", "new-env-bundle", async (p) => {
  await nav(p, "Credentials"); await p.getByRole("button", { name: "New env bundle" }).click(); await sleep(500);
  const d = D(p);
  const fields = d.locator('input:not([type="checkbox"])');
  await fields.nth(0).fill("service-settings");
  await fields.nth(1).fill("Environment settings for service agents");
  await d.getByRole("button", { name: "Add row" }).click();
  await fields.nth(2).fill("APP_ENV");
  await fields.nth(3).fill("staging");
  await d.getByRole("button", { name: "Add row" }).click();
  await fields.nth(4).fill("LOG_LEVEL");
  await fields.nth(5).fill("debug");
  await shoot(p, img("new-env-bundle"), { locator: d, pad: 0 });
  await closeDialogs(p);
});
def("local", "admin", "api-keys", async (p) => {
  await nav(p, "API keys");
  const existing = await api(p, "GET", "/api/auth/keys");
  if (!existing.some((key) => key.name === "docs-example")) {
    await p.getByRole("button", { name: "Create key" }).click(); await sleep(400);
    const d = D(p);
    await d.locator("input").first().fill("docs-example");
    await d.getByRole("button", { name: "Create key", exact: true }).click(); await sleep(800);
    await d.getByRole("button", { name: "Done", exact: true }).click(); await sleep(900);
  }
  await shoot(p, img("api-keys"));
});
def("local", "alice", "alice-credentials", async (p) => { await nav(p, "Credentials"); await shoot(p, img("alice-credentials")); });
def("local", "admin", "admin-credentials", async (p) => { await nav(p, "Credentials"); await shoot(p, img("admin-credentials")); });
def("local", "alice", "repositories", async (p) => { await nav(p, "Repositories"); await shoot(p, img("repositories")); });
def("local", "alice", "alice-saved-configs", async (p) => { await nav(p, "Saved configs"); await shoot(p, img("alice-saved-configs")); });
def("local", "admin", "admin-saved-configs", async (p) => { await nav(p, "Saved configs"); await shoot(p, img("admin-saved-configs")); });
for (const group of ["defaults", "storage", "routing", "policy", "users", "sandbox-permissions", "backup", "status"]) {
  def("local", "admin", `settings-${group}`, async (p) => {
    await settingsGroup(p, group);
    await shoot(p, img(`settings-${group}`));
  });
}
def("local", "admin", "harness", async (p) => { await nav(p, "Harness"); await shoot(p, img("harness")); });
// The header's warning badges show their full text in a tooltip. Focus the
// badge: a clipped screenshot resizes the page, which would end a hover.
const showBadgeText = async (p, label) => {
  await p.locator('[role="note"]', { hasText: label }).first().focus();
  await p.getByRole("tooltip").waitFor({ timeout: 5000 });
};
def("local", "admin", "09-banner-bob", async (p) => { await openAgent(p, "bob-reviewer"); await showBadgeText(p, "Owner"); await shoot(p, img("09-banner-bob"), { clip: top() }); });
def("local", "admin", "08-banner-unowned", async (p) => { await openAgent(p, "shared-builder"); await showBadgeText(p, "Owner"); await shoot(p, img("08-banner-unowned"), { clip: top() }); });
def("local", "admin", "agent-page-privileged-warning", async (p) => { await openAgent(p, "shared-builder"); await showBadgeText(p, "Privileged BuildKit"); await shoot(p, img("agent-page-privileged-warning"), { clip: top() }); });
def("local", "alice", "agent-page-psa-badge", async (p) => { await openAgent(p, "web-app"); await shoot(p, img("agent-page-psa-badge"), { clip: { x: SIDEBAR, y: 0, width: 760, height: 56 } }); });
def("local", "alice", "status", async (p) => { await openAgent(p, "web-app", "Status"); await shoot(p, img("status")); });

// ---------------------------------------------------------------- create dialog
const D = (p) => dialog(p);
const openNew = async (p, name = "api-service") => {
  await home(p); await p.getByRole("button", { name: "New instance" }).click(); await sleep(800);
  await p.locator("#instance-name").fill(name); await sleep(300);
};
const advanced = async (p) => { await D(p).getByText("Advanced", { exact: true }).click(); await sleep(700); };
// Section headings are upper-cased with CSS; match their text case-insensitively.
const scrollTo = async (p, text) => { await D(p).getByText(new RegExp(`^${text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`, "i")).first().scrollIntoViewIfNeeded(); await sleep(400); };
const gateway = (p) => D(p).locator('select[aria-label="LLM gateway"]');
// Click the "Add" (or other) button in the picker row whose title is exactly `name`.
const pickRow = async (p, name, button = "Add") => {
  const ok = await p.evaluate(([name, button]) => {
    const dlg = [...document.querySelectorAll("[role=dialog]")].at(-1);
    const hasName = (el) => [...el.querySelectorAll("*")].some((e) => [...e.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim() === name));
    // Pickers: the whole row is one button whose text ends with the action ("…Add").
    const rowButton = [...dlg.querySelectorAll("button")].find((x) => x.textContent.trim() !== button && x.textContent.trim().endsWith(button) && hasName(x));
    if (rowButton) { rowButton.click(); return true; }
    // Lists: a separate action button next to the item's name.
    for (const b of [...dlg.querySelectorAll("button")].filter((x) => x.textContent.trim() === button)) {
      let row = b.parentElement;
      while (row && row !== dlg) {
        if ([...row.querySelectorAll("button")].filter((x) => x.textContent.trim() === button).length > 1) break;
        if ([...row.querySelectorAll("*")].some((e) => [...e.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim() === name))) { b.click(); return true; }
        row = row.parentElement;
      }
    }
    return false;
  }, [name, button]);
  if (!ok) throw new Error(`no "${button}" row for ${name}`);
  await sleep(700);
};
const inDialog = async (p, file) => shoot(p, img(file), { locator: D(p), pad: 0 });
const closeDialogs = async (p) => { for (let i = 0; i < 3; i++) { await p.keyboard.press("Escape"); await sleep(300); } };
const topDialog = (p) => p.locator("[role=dialog]").last();
const topButton = (p, name) => topDialog(p).getByRole("button", { name, exact: true }).first();

def("local", "alice", "new-instance", async (p) => {
  await openNew(p);
  const gateways = gateway(p);
  if (await gateways.locator('option[value="team-gateway"]').count()) await gateways.selectOption("team-gateway");
  await sleep(400);
  await inDialog(p, "new-instance"); await closeDialogs(p);
});
def("local", "alice", "new-instance-backup", async (p) => {
  await openNew(p); await D(p).getByRole("button", { name: "From backup file" }).click(); await sleep(800);
  await shoot(p, img("new-instance-backup"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});
def("local", "alice", "new-instance-advanced", async (p) => {
  await openNew(p); await advanced(p); await scrollTo(p, "RUNTIME"); await inDialog(p, "new-instance-advanced"); await closeDialogs(p);
});
def("local", "admin", "create-node-scheduling", async (p) => {
  await p.goto("/");
  const before = await api(p, "GET", "/api/settings/node-scheduling");
  await api(p, "PUT", "/api/settings/node-scheduling", { allowNodeScheduling: true });
  try {
    await openNew(p); await advanced(p); await scrollTo(p, "Node selector");
    await D(p).getByRole("button", { name: "Add selector" }).click();
    await D(p).getByLabel("Node selector 1 key").fill("workload.example.com/pool");
    await D(p).getByLabel("Node selector 1 value").fill("agents");
    await D(p).getByRole("button", { name: "Add toleration" }).click();
    await D(p).getByLabel("Toleration 1 key").fill("workload.example.com/pool");
    await D(p).getByLabel("Toleration 1 value").fill("agents");
    await D(p).getByLabel("Toleration 1 effect").click();
    await p.getByRole("option", { name: "NoSchedule", exact: true }).last().click();
    await scrollTo(p, "Node selector"); await inDialog(p, "create-node-scheduling"); await closeDialogs(p);
  } finally {
    await api(p, "PUT", "/api/settings/node-scheduling", { allowNodeScheduling: before.allowNodeScheduling === true });
  }
});
def("local", "alice", "new-instance-resources", async (p) => {
  await openNew(p); await advanced(p);
  await D(p).getByLabel("CPU request").fill("500m"); await D(p).getByLabel("Memory request").fill("1Gi"); await D(p).getByLabel("Memory limit").fill("512Mi");
  await sleep(400); await D(p).getByLabel("Memory limit").scrollIntoViewIfNeeded(); await D(p).getByText(/^resources$/i).first().scrollIntoViewIfNeeded(); await p.mouse.wheel(0, 120); await sleep(400);
  await inDialog(p, "new-instance-resources"); await closeDialogs(p);
});
def("local", "alice", "volume-retention", async (p) => {
  await openNew(p); await advanced(p); await D(p).locator("select").filter({ has: p.locator("option", { hasText: "Retain" }) }).selectOption({ index: 1 }); await sleep(400);
  await scrollTo(p, "Volume retention"); await inDialog(p, "volume-retention"); await closeDialogs(p);
});
def("local", "admin", "create-hostname", async (p) => {
  await openNew(p); await advanced(p); await scrollTo(p, "EXPOSURE");
  await D(p).getByRole("checkbox", { name: "Generate default hostname" }).first().check(); await sleep(400);
  await scrollTo(p, "EXPOSURE"); await inDialog(p, "create-hostname"); await closeDialogs(p);
});
def("local", "alice", "opencode-json-managed-keys", async (p) => {
  await openNew(p); await gateway(p).selectOption("team-gateway"); await sleep(300); await advanced(p);
  const ed = D(p).getByLabel("opencode.json");
  await ed.click(); await p.keyboard.press("Control+A");
  await p.keyboard.insertText('{\n  "model": "llm/hybrid",\n  "provider": { "llm": { "options": { "timeout": 600000 } } },\n  "autoupdate": false\n}');
  await sleep(800); await scrollTo(p, "OPENCODE.JSON"); await inDialog(p, "opencode-json-managed-keys"); await closeDialogs(p);
});
def("local", "alice", "new-instance-repo-picker", async (p) => {
  await openNew(p); await step(p, "Repositories"); await D(p).getByRole("button", { name: "Add repository" }).click(); await sleep(800);
  await shoot(p, img("new-instance-repo-picker"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});
def("local", "alice", "new-instance-repositories", async (p) => {
  await openNew(p); await step(p, "Repositories"); await D(p).getByRole("button", { name: "Add repository" }).click(); await sleep(800);
  await topDialog(p).getByText("web-app", { exact: true }).first().click(); await sleep(400);
  const add = topDialog(p).getByRole("button", { name: /^Add( 1)?( selected)?$/ }).first();
  if (await add.count()) await add.click(); else await topButton(p, "Close").click();
  await sleep(600); if ((await p.locator("[role=dialog]").count()) > 1) { await topButton(p, "Close").click(); await sleep(400); }
  await inDialog(p, "new-instance-repositories"); await closeDialogs(p);
});
def("local", "alice", "new-instance-capability-picker", async (p) => {
  await openNew(p); await step(p, "Capabilities"); await D(p).getByRole("button", { name: "Add capability" }).click(); await sleep(800);
  await shoot(p, img("new-instance-capability-picker"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});
const addCapability = async (p, name) => {
  await D(p).getByRole("button", { name: "Add capability" }).click(); await sleep(700);
  await pickRow(p, name);
  if ((await p.locator("[role=dialog]").count()) > 1) { await topButton(p, "Close").click(); await sleep(400); }
};
def("local", "alice", "new-instance-capabilities", async (p) => {
  await openNew(p); await step(p, "Capabilities"); await addCapability(p, "Browser"); await inDialog(p, "new-instance-capabilities"); await closeDialogs(p);
});
// Telegram without its credential: the row names the missing keys and links to the setup guide.
def("local", "alice", "telegram-capability", async (p) => {
  await openNew(p); await step(p, "Capabilities"); await addCapability(p, "Telegram"); await inDialog(p, "telegram-capability"); await closeDialogs(p);
});
def("local", "alice", "create-browser-choice", async (p) => {
  await openNew(p); await step(p, "Capabilities"); await addCapability(p, "Browser");
  await D(p).getByRole("button", { name: "Add capability" }).click(); await sleep(700);
  await topDialog(p).getByText("Browser (headless)", { exact: true }).first().scrollIntoViewIfNeeded();
  await shoot(p, img("create-browser-choice")); await closeDialogs(p);
});
def("local", "alice", "toolbox-off", async (p) => {
  await openNew(p); await step(p, "Capabilities"); await addCapability(p, "Browser");
  await pickRow(p, "Toolbox", "Remove");
  await inDialog(p, "toolbox-off"); await closeDialogs(p);
});
const addSkills = async (p) => {
  await step(p, "Skills");
  await D(p).getByRole("button", { name: "Add skill" }).click(); await sleep(700);
  for (const n of ["code-review", "release-notes"]) { await topDialog(p).getByText(n, { exact: true }).first().click(); await sleep(400); }
  if ((await p.locator("[role=dialog]").count()) > 1) { await topButton(p, "Close").click(); await sleep(400); }
};
def("local", "alice", "new-instance-skills", async (p) => {
  await openNew(p); await addSkills(p); await inDialog(p, "new-instance-skills"); await closeDialogs(p);
});
def("local", "alice", "new-instance-skill-view", async (p) => {
  await openNew(p); await addSkills(p); await D(p).getByRole("button", { name: "View", exact: true }).first().click(); await sleep(800);
  await shoot(p, img("new-instance-skill-view"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});
const credentialsStep = async (p) => {
  await step(p, "Credentials");
  for (const s of await D(p).locator("select").all()) {
    const labels = await s.locator("option").allTextContents();
    if (labels.includes("github-deploy-key")) await s.selectOption({ label: "github-deploy-key" });
  }
  await D(p).getByRole("button", { name: "Add env secret" }).click(); await sleep(700);
  for (const n of ["llm-gateway-key", "github-cli"]) await topDialog(p).locator("label, div").filter({ hasText: new RegExp(`^${n}`) }).locator("input[type=checkbox], button[role=checkbox]").first().click();
  await sleep(300); await topButton(p, "Close").click(); await sleep(500);
};
def("local", "alice", "new-instance-credentials", async (p) => {
  await openNew(p); await credentialsStep(p); await inDialog(p, "new-instance-credentials"); await closeDialogs(p);
});
def("local", "alice", "new-instance-files", async (p) => {
  await openNew(p); await credentialsStep(p);
  await D(p).getByRole("button", { name: "Add staging-kubeconfig" }).click(); await sleep(600);
  await D(p).getByText(/^files/i).first().scrollIntoViewIfNeeded(); await sleep(300);
  await inDialog(p, "new-instance-files"); await closeDialogs(p);
});
def("local", "alice", "new-instance-env-vars", async (p) => {
  await openNew(p); await step(p, "Credentials");
  for (const [k, v] of [["LOG_LEVEL", "debug"], ["APP_ENV", "staging"]]) {
    await D(p).getByRole("button", { name: "Add variable" }).click(); await sleep(300);
    await D(p).getByPlaceholder("NAME").last().fill(k); await D(p).getByPlaceholder("Value").last().fill(v);
  }
  await D(p).getByText(/^environment variables/i).first().scrollIntoViewIfNeeded(); await sleep(300);
  await inDialog(p, "new-instance-env-vars"); await closeDialogs(p);
});
def("local", "alice", "new-instance-review", async (p) => {
  await openNew(p); await gateway(p).selectOption("team-gateway"); await sleep(300);
  await step(p, "Repositories"); await D(p).getByRole("button", { name: "Add repository" }).click(); await sleep(700);
  await topDialog(p).getByText("web-app", { exact: true }).first().click(); await sleep(400);
  while ((await p.locator("[role=dialog]").count()) > 1) { await topButton(p, "Close").click(); await sleep(400); }
  await credentialsStep(p); await step(p, "Review"); await inDialog(p, "new-instance-review"); await closeDialogs(p);
});

// ---------------------------------------------------------------- agent page
const typeInTerminal = async (p, text) => {
  const box = await p.locator("iframe").first().boundingBox();
  await p.mouse.click(box.x + box.width / 2, box.y + box.height - 60); await sleep(600);
  await p.keyboard.type(text, { delay: 15 }); await sleep(300); await p.keyboard.press("Enter");
};
def("local", "alice", "terminal", async (p) => {
  await openAgent(p, "web-app"); await sleep(3000);
  await typeInTerminal(p, "Which folders hold the Go code, and what is each one for? Answer in three short bullets.");
  await sleep(Number(process.env.ANSWER_WAIT_MS || 150000));
  await shoot(p, img("terminal"));
  // Focus mode on the same answer. The setting is remembered per browser, so leave it again.
  await p.getByRole("button", { name: "Enter focus mode" }).click(); await sleep(1500);
  await shoot(p, img("agent-page-focus"));
  await p.getByRole("button", { name: "Exit focus mode" }).click(); await sleep(500);
});
def("local", "alice", "agent-page-menu", async (p) => {
  await openAgent(p, "docs-writer"); await sleep(3000);
  await p.getByRole("button", { name: "More actions" }).first().click(); await sleep(600);
  await shoot(p, img("agent-page-menu")); await p.keyboard.press("Escape");
});
def("local", "alice", "agent-page-files", async (p) => {
  await openAgent(p, "web-app", "Files"); await shoot(p, img("agent-page-files"));
});
// Also checks the copy/paste steps in docs/use/agent-page.md (Browser):
// paste into the remote browser through noVNC's clipboard panel, then copy
// back out. Logs what the remote side ended up with.
def("local", "alice", "agent-page-browser", async (p) => {
  await openAgent(p, "web-app", "Browser"); await sleep(6000);
  // The Browser tab's frame redirects to noVNC's vnc.html; find it by URL.
  const vnc = p.frames().find((f) => f.url().includes("vnc.html"));
  if (!vnc) throw new Error("noVNC frame not found");
  // DOM clicks inside the frame: a coordinate click on the slide-out handle can land on the parent page.
  await vnc.evaluate(() => document.getElementById("noVNC_control_bar_handle").click()); await sleep(800);
  await vnc.evaluate(() => document.getElementById("noVNC_clipboard_button").click()); await sleep(600);
  const box = vnc.locator("#noVNC_clipboard_text");
  await box.fill("https://docs.example.com/getting-started"); await box.blur(); await sleep(800);
  // Click the remote address bar (top of the remote screen) and paste.
  const canvas = await vnc.locator("canvas").first().boundingBox();
  const bar = { x: canvas.x + canvas.width * 0.6, y: canvas.y + 62 };
  await p.mouse.click(bar.x, bar.y, { clickCount: 3 }); await sleep(500);
  await p.keyboard.press("Control+V"); await sleep(1000);
  await p.keyboard.press("Escape"); await sleep(300);
  // The triple-click selection was synced into the box; show the pasted text there again.
  await box.fill("https://docs.example.com/getting-started"); await sleep(300);
  await shoot(p, img("agent-page-browser"));
  // Copy out. Ctrl+C in the remote browser doesn't reach the box (only the
  // remote mouse selection is synced), so select with the mouse instead.
  await box.fill(""); await box.blur();
  await p.mouse.dblclick(bar.x, bar.y); await sleep(1500);
  console.log("noVNC clipboard after remote mouse selection:", JSON.stringify(await box.inputValue()));
});

// ---------------------------------------------------------------- tasks
def("local", "alice", "task-output", async (p) => { await openAgent(p, "nightly-tests"); await sleep(2000); await shoot(p, img("task-output")); });
def("local", "alice", "rerun-dialog", async (p) => {
  await openAgent(p, "nightly-tests"); await p.getByRole("button", { name: "Re-run" }).click(); await sleep(800);
  await shoot(p, img("rerun-dialog"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});
def("local", "alice", "tasks-01-run-dialog", async (p) => {
  await openAgent(p, "web-app", "Tasks"); await p.getByRole("button", { name: "Run task" }).first().click(); await sleep(800);
  await topDialog(p).locator("textarea").fill("Run the Go unit tests under internal/instances and summarize any failures in a short list.");
  await sleep(400); await shoot(p, img("tasks-01-run-dialog"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});

// ---------------------------------------------------------------- harness (admin)
const harness = async (p, tab) => { await nav(p, "Harness"); if (tab) { await p.locator("main").getByRole("button", { name: tab, exact: true }).first().click(); await sleep(1500); } };
const capability = async (p, name, tab) => {
  await harness(p); await p.locator("main").getByText(name, { exact: true }).first().click(); await sleep(1500);
  if (tab) { await p.locator("main").getByRole("button", { name: tab, exact: true }).first().click(); await sleep(1500); }
};
def("local", "admin", "harness-capability-overview", async (p) => { await capability(p, "Browser"); await shoot(p, img("harness-capability-overview")); });
def("local", "admin", "harness-capability-fleet", async (p) => { await capability(p, "Browser", "Fleet settings"); await shoot(p, img("harness-capability-fleet")); });
def("local", "admin", "harness-capability-skill", async (p) => { await capability(p, "Browser", "Skill"); await shoot(p, img("harness-capability-skill")); });
def("local", "admin", "harness-definition", async (p) => { await capability(p, "Container registry", "Definition"); await shoot(p, img("harness-definition")); });
def("local", "admin", "harness-definition-edited", async (p) => {
  await capability(p, "Container registry", "Definition");
  // Change the summary (the Form's first text area) and save.
  await p.locator("main textarea").first().fill("An in-cluster container registry for push/pull, for the team's build agents."); await sleep(300);
  await p.locator("main").getByRole("button", { name: /^Save/ }).first().click(); await sleep(2500);
  await p.mouse.wheel(0, -3000); await sleep(300);
  await shoot(p, img("harness-definition-edited"));
  await p.locator("main").getByRole("button", { name: "View diff" }).first().click(); await sleep(1000);
  await shoot(p, img("harness-definition-diff"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
  // Back to the built-in definition.
  await p.locator("main").getByRole("button", { name: "Reset" }).first().click(); await sleep(800);
  const confirm = topDialog(p).getByRole("button", { name: /^(Reset|Confirm)/ }).first();
  if (await confirm.count()) { await confirm.click(); await sleep(1500); }
});
def("local", "admin", "harness-namespace-defaults", async (p) => {
  await harness(p); await p.locator("main").getByRole("button", { name: "Namespace defaults" }).click(); await sleep(1000);
  await shoot(p, img("harness-namespace-defaults"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});
def("local", "admin", "harness-toolbox", async (p) => { await harness(p, "Toolbox"); await shoot(p, img("harness-toolbox")); });
def("local", "admin", "harness-toolbox-pull-credential", async (p) => {
  const credential = (await api(p, "GET", "/api/credentials")).find((item) => item.name === "demo-registry-demo");
  if (!credential) throw new Error("demo registry credential is missing");
  await harness(p, "Toolbox");
  await p.getByRole("button", { name: "Add image" }).click(); await sleep(500);
  const d = topDialog(p);
  const fields = d.locator("input");
  await fields.nth(0).fill("demo-tools");
  await fields.nth(1).fill("registry.example.com/team/agent-tools");
  await fields.nth(2).fill("example");
  await d.getByRole("combobox").click();
  await p.getByRole("option", { name: /demo-registry-demo/ }).click(); await sleep(500);
  await shoot(p, img("harness-toolbox-pull-credential"), { locator: d, pad: 0 });
  await closeDialogs(p);
});

// Webhooks are available in local mode. Fixtures are created with a fake
// write-only secret, then removed even if either screenshot fails.
def("webhooks", "alice", "webhooks-list", async (p) => {
  const ids = await createScreenshotWebhooks(p);
  try { await nav(p, "Webhooks"); await shoot(p, img("webhooks-list")); }
  finally { await removeScreenshotWebhooks(p, ids); }
});
def("webhooks", "alice", "webhooks-editor", async (p) => {
  const ids = await createScreenshotWebhooks(p);
  try {
    await nav(p, "Webhooks");
    const row = p.locator("tr").filter({ hasText: "docs-review" }).first();
    await row.locator('button[title="Edit"]').click(); await sleep(1500);
    // Preserve the original full-form capture's wide full-page crop.
    await p.setViewportSize({ width: 1905, height: 900 });
    await shoot(p, img("webhooks-editor"), { fullPage: true });
  } finally { await removeScreenshotWebhooks(p, ids); }
});

// ---------------------------------------------------------------- tasks on a persistent agent
// Run `seed.sh queue-tasks` first: these need a running task, a queued one
// and a cancelled one on web-app. tasks-06a needs the long task finished.
def("tasks", "alice", "tasks-03b-queued-cancelled", async (p) => {
  await openAgent(p, "web-app", "Tasks"); await sleep(3000); await shoot(p, img("tasks-03b-queued-cancelled"));
});
def("tasks", "alice", "tasks-04a-table-chip", async (p) => { await home(p); await shoot(p, img("tasks-04a-table-chip")); });
def("tasks", "alice", "tasks-05a-stop-dialog", async (p) => {
  await home(p);
  const row = p.locator("tr").filter({ has: p.getByText("web-app", { exact: true }) }).first();
  await row.getByRole("button", { name: "Stop", exact: true }).click(); await sleep(1000);
  await shoot(p, img("tasks-05a-stop-dialog"), { locator: topDialog(p), pad: 0 });
  await topDialog(p).getByRole("button", { name: "Cancel", exact: true }).click(); await sleep(500);
});
def("tasks-done", "alice", "tasks-06a-finished-output", async (p) => {
  await openAgent(p, "web-app", "Tasks"); await sleep(1500);
  await p.locator("main").getByText(/^Run the shell command/).first().click(); await sleep(2000);
  await shoot(p, img("tasks-06a-finished-output"));
});

// ---------------------------------------------------------------- editing, deleting, sessions
const rowButton = async (p, agent, name) => {
  const row = p.locator("tr").filter({ has: p.getByText(agent, { exact: true }) }).first();
  await row.getByRole("button", { name, exact: true }).click(); await sleep(1200);
};
def("tasks-done", "alice", "edit-review-diff", async (p) => {
  await home(p); await rowButton(p, "docs-writer", "Edit");
  await step(p, "Credentials");
  await D(p).getByRole("button", { name: "Add variable" }).click(); await sleep(300);
  await D(p).getByPlaceholder("NAME").last().fill("LOG_LEVEL"); await D(p).getByPlaceholder("Value").last().fill("debug");
  await step(p, "Review"); await inDialog(p, "edit-review-diff"); await closeDialogs(p);
});
// Needs a throwaway agent with Retain: `seed.sh retain-agent`.
def("tasks-done", "alice", "volume-retention-delete", async (p) => {
  await home(p); await rowButton(p, "scratch-pad", "Delete");
  await shoot(p, img("volume-retention-delete"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});
// session-expired.png is not scripted: that view only appears in auth.mode=proxy (README.md).
// After `seed.sh unshare`: the admin stopped sharing team-npm-token, which web-app still uses.
def("unshared", "alice", "alice-edit-unshared-credential", async (p) => {
  await home(p); await rowButton(p, "web-app", "Edit"); await step(p, "Credentials");
  await inDialog(p, "alice-edit-unshared-credential"); await closeDialogs(p);
});
// After `seed.sh delete-old-key`: old-api-key, used by docs-writer, was deleted behind AgentHive's back.
def("deleted", "alice", "edit-missing-reference", async (p) => {
  await home(p); await rowButton(p, "docs-writer", "Edit"); await sleep(800);
  await inDialog(p, "edit-missing-reference"); await closeDialogs(p);
});
// After `seed.sh edit-skill`: code-review changed, so web-app shows Skills outdated.
def("skill-edited", "alice", "skills-outdated-dialog", async (p) => {
  await home(p); await p.getByText("Skills outdated").first().click(); await sleep(1500);
  await shoot(p, img("skills-outdated-dialog"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});

// ---------------------------------------------------------------- AgentHive access and terminal tabs
// After `seed.sh access`: alice's "orchestrator" has the agenthive-access
// capability and two children it created with its key (release-notes is
// deletion-protected), and a second terminal tab named "review".
// The innermost element of `main` matching `sel` that contains every given text.
const innermost = (p, sel, ...texts) => texts.reduce((l, t) => l.filter({ hasText: t }), p.locator(`main ${sel}`)).last();
def("access", "alice", "access-capability-settings", async (p) => {
  await openNew(p, "planner"); await step(p, "Capabilities"); await addCapability(p, "AgentHive access");
  await D(p).getByText("Max concurrent children").first().evaluate((e) => e.scrollIntoView({ block: "center" })); await sleep(300);
  await D(p).getByLabel("Max concurrent children").fill("3"); await sleep(300);
  await inDialog(p, "access-capability-settings"); await closeDialogs(p);
});
def("access", "alice", "access-agent-card", async (p) => {
  await openAgent(p, "orchestrator", "Status");
  await shoot(p, img("access-agent-card"), { locator: innermost(p, "*", "AgentHive access", "Rotate key", "release-notes"), pad: 2 });
});
def("access", "alice", "terminal-tabs", async (p) => {
  await openAgent(p, "orchestrator");
  await shoot(p, img("terminal-tabs"), { locator: p.getByRole("tablist", { name: "Terminal sessions" }), pad: 8 });
});
def("access", "alice", "access-delete-parent", async (p) => {
  await home(p); await rowButton(p, "orchestrator", "Delete");
  await shoot(p, img("access-delete-parent"), { locator: topDialog(p), pad: 0 }); await closeDialogs(p);
});
def("access", "alice", "access-table", async (p) => {
  await home(p); await tableView(p);
  await shoot(p, img("access-table"), { locator: p.locator("main table").first() });
});
def("access", "alice", "access-hive", async (p) => { await home(p); await hiveView(p); await shoot(p, img("access-hive")); await tableView(p); });
def("access", "admin", "access-harness-overview", async (p) => { await capability(p, "AgentHive access"); await shoot(p, img("access-harness-overview")); });
def("access", "admin", "access-harness-fleet", async (p) => { await capability(p, "AgentHive access", "Fleet settings"); await shoot(p, img("access-harness-fleet")); });
def("access", "admin", "access-harness-skill", async (p) => { await capability(p, "AgentHive access", "Skill"); await shoot(p, img("access-harness-skill")); });
def("access", "admin", "access-harness-agents", async (p) => { await capability(p, "AgentHive access", "Agents"); await shoot(p, img("access-harness-agents")); });
// Last: rotating restarts the agent. The confirmation, then the card afterwards.
def("access", "alice", "access-rotate", async (p) => {
  await openAgent(p, "orchestrator", "Status"); await p.locator("main").getByRole("button", { name: "Rotate key" }).click(); await sleep(800);
  await shoot(p, img("access-rotate-confirm"), { locator: topDialog(p), pad: 0 });
  await topDialog(p).getByRole("button", { name: /^Rotate/ }).last().click(); await sleep(3000);
  await shoot(p, img("access-rotated"), { locator: innermost(p, "*", "AgentHive access", "Rotate key", "release-notes"), pad: 2 });
});

// ---------------------------------------------------------------- Agent Templates (#916)
// After `seed.sh templates`: go-fixer (personal, alice), image-builder (shared, admin),
// pr-orchestrator (limited to go-fixer), go-fixer-demo (created from go-fixer).
def("templates", "admin", "templates-page", async (p) => {
  await nav(p, "Templates");
  await shoot(p, img("templates-page"));
});
def("templates", "alice", "templates-picker", async (p) => {
  await home(p);
  await p.getByRole("button", { name: "New instance" }).click(); await sleep(800);
  // Switch to "From template" view
  await D(p).getByRole("button", { name: "From template" }).click(); await sleep(800);
  await shoot(p, img("templates-picker"), { locator: D(p), pad: 0 });
  await closeDialogs(p);
});
def("templates", "alice", "templates-fill-form", async (p) => {
  await home(p);
  await p.getByRole("button", { name: "New instance" }).click(); await sleep(800);
  await D(p).getByText("From template").first().click(); await sleep(800);
  // Pick go-fixer from "Mine"
  await topDialog(p).getByText("go-fixer", { exact: true }).first().click(); await sleep(800);
  await shoot(p, img("templates-fill-form"), { locator: D(p), pad: 0 });
  await closeDialogs(p);
});
def("templates", "admin", "templates-parameters-editor", async (p) => {
  await nav(p, "Templates");
  // Edit go-fixer template
  const row = p.locator("tr").filter({ has: p.getByText("go-fixer", { exact: true }) }).first();
  await row.getByRole("button", { name: "Edit" }).click(); await sleep(1000);
  await step(p, "Parameters"); await sleep(800);
  await inDialog(p, "templates-parameters-editor");
  await closeDialogs(p);
});
def("templates", "alice", "templates-agent-row", async (p) => {
  await home(p);
  await shoot(p, img("templates-agent-row"), { locator: p.locator("main table").first() });
});
// Optional: AgentHive access "Only from these templates" control
def("templates", "admin", "access-template-restriction", async (p) => {
  await openNew(p, "test-orchestrator");
  await step(p, "Capabilities");
  await addCapability(p, "AgentHive access");
  await D(p).getByText("Only from these templates").first().scrollIntoViewIfNeeded(); await sleep(300);
  await D(p).getByText("Only from these templates").first().click(); await sleep(800);
  // Pick go-fixer so the shot shows a template chip, not an empty list.
  await D(p).getByLabel("Add template").selectOption({ label: "go-fixer" }); await sleep(300);
  await D(p).getByRole("button", { name: "Add template", exact: true }).click(); await sleep(600);
  await D(p).getByText("go-fixer").first().scrollIntoViewIfNeeded(); await sleep(300);
  await inDialog(p, "access-template-restriction");
  await closeDialogs(p);
});

// ---------------------------------------------------------------- proxy (auth.mode=none, egressProxy.enabled=true, mode Default, agent web-app)
def("proxy", null, "network-egress-proxy", async (p) => {
  await p.goto("/network"); await sleep(2500);
  const t = tile(p, "Egress proxy"); await t.scrollIntoViewIfNeeded(); await sleep(500);
  await shoot(p, img("network-egress-proxy"), { locator: t });
});
def("proxy", null, "new-instance-proxy", async (p) => {
  await openNew(p); await step(p, "Network"); await sleep(800);
  await inDialog(p, "new-instance-proxy"); await closeDialogs(p);
});
def("proxy", null, "agent-network-proxy", async (p) => {
  // The sidebar has a Network entry too, so pick the tab inside the page.
  await openAgent(p, "web-app"); await p.locator("main").getByRole("button", { name: "Network", exact: true }).first().click(); await sleep(2500);
  await shoot(p, img("agent-network-proxy"), { clip: { x: SIDEBAR, y: 0, width: VIEWPORT.width - SIDEBAR, height: VIEWPORT.height } });
});

// ---------------------------------------------------------------- runner
const [phase, ...only] = process.argv.slice(2);
if (!shots[phase]) { console.error(`usage: capture.mjs ${Object.keys(shots).join("|")} [shot ...]`); process.exit(2); }
const browser = await startBrowser();
const pages = {};
const pageFor = async (user) => {
  if (!(user in pages)) pages[user] = await newUserPage(browser, BASE, user === "anon" ? null : user, user === "admin" ? ADMIN_PW : PW);
  return pages[user];
};
let failed = 0;
for (const [name, { user, fn }] of Object.entries(shots[phase])) {
  if (only.length && !only.includes(name)) continue;
  const p = await pageFor(user);
  try { await fn(p); } catch (e) { failed++; console.error(`FAILED ${name}: ${e.message.split("\n")[0]}`); }
  if (p.errors.length) { console.error(`console errors during ${name}:\n  ${p.errors.join("\n  ")}`); p.errors.length = 0; }
}
for (const p of Object.values(pages)) await p.context().close();
if (!process.env.BROWSER_CDP_URL) await browser.close();
process.exit(failed ? 1 : 0);
