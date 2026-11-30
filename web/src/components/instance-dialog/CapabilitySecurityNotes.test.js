import test from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CapabilitySecurityNotes } from "./CapabilitySecurityNotes.js";

test("rendered capability security notes explain enabled browser, registry, and sandbox limits", () => {
  const markup = renderToStaticMarkup(React.createElement(CapabilitySecurityNotes));
  assert.match(markup, /aria-label="Capability security notes"/);
  assert.match(markup, /When the browser capability is enabled, Chromium runs with its sandbox disabled/);
  assert.match(markup, /When the registry capability is enabled, the optional bundled registry is an unauthenticated in-cluster push target; its isolation depends on network-policy enforcement/);
  assert.match(markup, /When the Kubernetes sandbox capability is enabled, the agent gets Kubernetes access scoped to its sandbox namespace\. Other credentials and capabilities may provide additional access/);
});
