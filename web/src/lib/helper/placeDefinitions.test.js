import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { HELPER_PLACES } from "../docsLinks.js";

const docsRoot = resolve(fileURLToPath(new URL("../../../../docs/", import.meta.url)));

function docsSource(path) {
  const relative = path.replace(/^\/docs\//, "").replace(/#.*$/, "").replace(/\/$/, "");
  for (const candidate of [resolve(docsRoot, `${relative}.md`), resolve(docsRoot, relative, "index.md")]) {
    try { return readFileSync(candidate, "utf8"); } catch { /* try next docs layout */ }
  }
  return "";
}

function slug(heading) {
  return heading.toLowerCase().replace(/<[^>]*>/g, "").replace(/[^\p{L}\p{N}_ -]/gu, "").trim().replace(/\s+/g, "-");
}

test("every helper place has a real docs page and anchor", () => {
  for (const [id, place] of Object.entries(HELPER_PLACES)) {
    const [path, anchor] = place.docsPage.split("#");
    const source = docsSource(path);
    assert.ok(source, `${id} points to missing docs page ${path}`);
    if (!anchor) continue;
    const anchors = new Set();
    for (const line of source.split(/\r?\n/)) {
      const explicit = line.match(/\{#([^}]+)\}/)?.[1];
      if (explicit) anchors.add(explicit);
      const heading = line.match(/^#{1,6}\s+(.+?)(?:\s+\{#[^}]+\})?\s*$/)?.[1];
      if (heading) anchors.add(slug(heading));
    }
    assert.ok(anchors.has(anchor), `${id} points to missing anchor #${anchor} in ${path}`);
  }
});

test("every place has suggested questions and no blocked context labels", () => {
  for (const [id, place] of Object.entries(HELPER_PLACES)) {
    assert.ok(place.suggestedQuestions.length >= 2 && place.suggestedQuestions.length <= 3, `${id} should have two or three suggestions`);
    for (const { label } of place.fields) {
      assert.doesNotMatch(label.toLowerCase(), /password|secret|token|credential|api key|ssh key|private key|environment/, `${id} has rejected label ${label}`);
    }
  }
});

test("failed-agent log context is optional and off by default with a warning", () => {
  const logs = HELPER_PLACES["agent/failed"].fields.find((field) => field.key === "logs");
  assert.equal(logs.canSwitchOff, true);
  assert.equal(logs.defaultOn, false);
  assert.match(logs.warning, /logs can contain secrets/i);
});
