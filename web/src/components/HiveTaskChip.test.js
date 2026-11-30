import { test } from "node:test";
import assert from "node:assert/strict";
import { renderToStaticMarkup } from "react-dom/server";
import { HiveTaskChip } from "./HiveTaskChip.js";

function instance(activeTask) {
  return { spec: { name: "build-agent" }, activeTask };
}

test("Hive chip renders compact queued detail, contextual full title, and disabled navigation", () => {
  const chip = HiveTaskChip({
    instance: instance({ status: "Running", startedAt: null, queuedCount: 12 }),
    context: "build-agent — Claude · Persistent agent · Running",
  });
  const markup = renderToStaticMarkup(chip);
  assert.match(markup, /disabled=""/);
  assert.match(markup, /TASK \+12/);
  assert.ok(markup.includes('title="build-agent — Claude · Persistent agent · Running\nActive task: TASK · 12 queued"'));
  assert.match(markup, /aria-label="Open tasks for build-agent\. TASK · 12 queued"/);
});

test("Hive chip activation opens Tasks and stops the hub click", () => {
  const agent = instance({ status: "Queued", queuedCount: 123 });
  const calls = [];
  const chip = HiveTaskChip({ instance: agent, context: "agent status", onOpenAgentTab: (...args) => calls.push(args) });
  let propagationStopped = false;
  chip.props.onClick({ stopPropagation: () => { propagationStopped = true; } });
  assert.equal(propagationStopped, true);
  assert.deepEqual(calls, [[agent, "tasks"]]);
  assert.match(renderToStaticMarkup(chip), />\+123 queued<\/span>/);
});

test("Hive chip omits empty task summaries", () => {
  assert.equal(HiveTaskChip({ instance: instance({ status: "Succeeded", queuedCount: 0 }), context: "agent" }), null);
});
