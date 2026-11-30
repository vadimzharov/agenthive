import test from "node:test";
import assert from "node:assert/strict";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CapabilitySecurityNotes } from "./CapabilitySecurityNotes.js";

test("rendered capability security notes explain browser, registry, and sandbox limits", () => {
  const markup = renderToStaticMarkup(React.createElement(CapabilitySecurityNotes));
  assert.match(markup, /aria-label="Capability security notes"/);
  assert.match(markup, /Browser \(Chromium\) runs with its sandbox disabled/);
  assert.match(markup, /in-cluster registry is unauthenticated; isolation depends on network policies/);
  assert.match(markup, /sandbox namespace has no separate authentication; access is scoped to that namespace/);
});
