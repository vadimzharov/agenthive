import test from "node:test";
import assert from "node:assert/strict";
import { parse } from "yaml";
import { yamlWithExtraPath } from "./agentDefinitionPath.js";

test("extra PATH field writes newline-separated directories to definition YAML", () => {
  const document = "apiVersion: agenthive.io/v1alpha1\nkind: AgentDefinition\nspec:\n  install:\n    image: example/agent:1\n";
  const updated = parse(yamlWithExtraPath(document, " /opt/hermes/bin \n/opt/hermes/.venv/bin\n"));
  assert.deepEqual(updated.spec.install.extraPath, ["/opt/hermes/bin", "/opt/hermes/.venv/bin"]);
});

test("clearing extra PATH removes the optional YAML field", () => {
  const document = "spec:\n  install:\n    image: example/agent:1\n    extraPath: [/opt/bin]\n";
  assert.equal(parse(yamlWithExtraPath(document, "")).spec.install.extraPath, undefined);
});
