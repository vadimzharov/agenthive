import { test } from "node:test";
import assert from "node:assert/strict";
import {
  capabilitiesFromInstance,
  capabilityIdsForDisplay,
  createCapabilitiesPayload,
  updateCapabilitiesPayload,
} from "./capabilityPayload.js";

test("capabilityIdsForDisplay returns ids including toolbox", () => {
  assert.deepStrictEqual(
    capabilityIdsForDisplay({ toolbox: { delivery: "copy" }, browser: {} }),
    ["toolbox", "browser"]
  );
});

test("capabilityIdsForDisplay returns empty for null/empty", () => {
  assert.deepStrictEqual(capabilityIdsForDisplay(null), []);
  assert.deepStrictEqual(capabilityIdsForDisplay({}), []);
});

test("capabilitiesFromInstance returns empty for no instance", () => {
  assert.deepStrictEqual(capabilitiesFromInstance(null), {});
  assert.deepStrictEqual(capabilitiesFromInstance({}), {});
  assert.deepStrictEqual(capabilitiesFromInstance({ spec: {} }), {});
});

test("capabilitiesFromInstance filters null entries", () => {
  assert.deepStrictEqual(
    capabilitiesFromInstance({ spec: { capabilities: { browser: {}, terminal: null } } }),
    { browser: {} }
  );
});

test("capabilitiesFromInstance copies settings", () => {
  const inst = { spec: { capabilities: { browser: { web: { external: true, host: "x" } } } } };
  const caps = capabilitiesFromInstance(inst);
  assert.deepStrictEqual(caps.browser.web, { external: true, host: "x" });
  caps.browser.web.external = false;
  assert.strictEqual(inst.spec.capabilities.browser.web.external, true);
});

test("createCapabilitiesPayload sends clean map", () => {
  assert.deepStrictEqual(
    createCapabilitiesPayload({
      browser: { web: { external: true, host: "x" } },
      "code-server": {},
    }),
    {
      browser: { web: { external: true, host: "x" } },
      "code-server": {},
    }
  );
});

test("createCapabilitiesPayload filters passwordSet and empty password", () => {
  assert.deepStrictEqual(
    createCapabilitiesPayload({
      browser: { web: { external: true, host: "x", passwordSet: true, password: "" } },
    }),
    { browser: { web: { external: true, host: "x" } } }
  );
});

test("createCapabilitiesPayload with new password keeps it", () => {
  assert.deepStrictEqual(
    createCapabilitiesPayload({
      browser: { web: { external: true, password: "secret" } },
    }),
    { browser: { web: { external: true, password: "secret" } } }
  );
});

test("updateCapabilitiesPayload: no-op", () => {
  const baseline = { browser: { web: { external: true, host: "x" } } };
  assert.deepStrictEqual(updateCapabilitiesPayload(baseline, { ...baseline }), {});
});

test("updateCapabilitiesPayload: add new capability", () => {
  const baseline = { browser: {} };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, { browser: {}, terminal: { tty: { external: false } } }),
    { terminal: { tty: { external: false } } }
  );
});

test("updateCapabilitiesPayload: remove capability", () => {
  assert.deepStrictEqual(
    updateCapabilitiesPayload({ browser: {}, terminal: {} }, { browser: {} }),
    { terminal: null }
  );
});

test("updateCapabilitiesPayload: change setting", () => {
  const baseline = { browser: { web: { external: false, host: "" } } };
  const current = { browser: { web: { external: true, host: "x" } } };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current),
    { browser: { web: { external: true, host: "x" } } }
  );
});

test("updateCapabilitiesPayload: surface turned off sends {external:false}", () => {
  const baseline = { browser: { web: { external: true, host: "old" } } };
  const current = { browser: { web: { external: false, host: "old" } } };
  const payload = updateCapabilitiesPayload(baseline, current);
  assert.deepStrictEqual(payload.browser.web, { external: false });
  assert.deepStrictEqual(payload.browser, { web: { external: false } });
});

test("updateCapabilitiesPayload: password omitted when empty", () => {
  const baseline = { browser: { web: { external: true, host: "x", passwordSet: true } } };
  const current = { browser: { web: { external: true, host: "x", passwordSet: true, password: "" } } };
  assert.deepStrictEqual(updateCapabilitiesPayload(baseline, current), {});
});

test("updateCapabilitiesPayload: password sent when newly typed", () => {
  const baseline = { browser: { web: { external: true, host: "x" } } };
  const current = { browser: { web: { external: true, host: "x", password: "new" } } };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current),
    { browser: { web: { password: "new" } } }
  );
});

test("updateCapabilitiesPayload: empty baseline and current", () => {
  assert.deepStrictEqual(updateCapabilitiesPayload({}, {}), {});
  assert.deepStrictEqual(updateCapabilitiesPayload(null, {}), {});
  assert.deepStrictEqual(updateCapabilitiesPayload({}, null), {});
});

// --- Toolbox tests (reviewer point 1) ---

test("createCapabilitiesPayload includes toolbox", () => {
  assert.deepStrictEqual(
    createCapabilitiesPayload({ toolbox: { delivery: "copy" }, browser: {} }),
    { toolbox: { delivery: "copy" }, browser: {} }
  );
});

test("updateCapabilitiesPayload: turning toolbox off sends {toolbox: null}", () => {
  const baseline = { toolbox: { delivery: "copy" }, browser: {} };
  const current = { browser: {} };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current),
    { toolbox: null }
  );
});

test("updateCapabilitiesPayload: toolbox delivery change sends only delivery", () => {
  const baseline = { toolbox: { delivery: "copy" } };
  const current = { toolbox: { delivery: "image-volume" } };
  assert.deepStrictEqual(
    updateCapabilitiesPayload(baseline, current),
    { toolbox: { delivery: "image-volume" } }
  );
});

test("capabilitiesFromInstance backfills toolbox from flat field", () => {
  const inst = { spec: { toolboxDisabled: false, toolsDeliveryMode: "image-volume" } };
  assert.deepStrictEqual(
    capabilitiesFromInstance(inst),
    { toolbox: { delivery: "image-volume" } }
  );
});

test("capabilitiesFromInstance does not backfill toolbox when disabled", () => {
  const inst = { spec: { toolboxDisabled: true } };
  assert.deepStrictEqual(capabilitiesFromInstance(inst), {});
});

test("capabilitiesFromInstance does not backfill toolbox from capabilities map", () => {
  const inst = { spec: { capabilities: { toolbox: { delivery: "image-volume" } }, toolboxDisabled: false } };
  assert.deepStrictEqual(
    capabilitiesFromInstance(inst),
    { toolbox: { delivery: "image-volume" } }
  );
});
