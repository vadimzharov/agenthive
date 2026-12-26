import test from "node:test";
import assert from "node:assert/strict";
import { howToChange, lineExplanation, lineName, linePlaces, stateText, summarySentence } from "./diagramWords.js";

test("diagram words cover known states and keep unknown contract values neutral", () => {
  assert.equal(stateText("ownerCanAdd"), "Owner can add");
  assert.equal(stateText("future-state"), "State unavailable");
  assert.match(lineExplanation({ reason: "future-reason" }), /did not provide/);
  assert.equal(lineName("future-line"), "Network connection");
  assert.match(lineExplanation({ reason: "no-ingress-peer" }), /stop answering/);
  assert.match(howToChange({ reason: "no-ports", state: "blocked" }), /no exposed ports/);
});

test("diagram copy renders places, ports and a server-state summary", () => {
  assert.deepEqual(linePlaces({ places: [{ kind: "namespace", value: "litellm", ports: ["TCP 4000"] }] }), ["litellm, TCP 4000"]);
  assert.match(howToChange({ state: "partly" }), /preset or ingress peer/);
  assert.match(summarySentence({ out: [{ id: "internet", state: "allowed" }, { id: "private", state: "blocked" }, { id: "cluster", state: "blocked" }] }), /reach the internet/);
  assert.match(summarySentence({ in: [{ id: "public", state: "problem" }], out: [] }, "New agents"), /Public hostnames will stop answering/);
  assert.match(summarySentence({ out: [{ id: "internet", state: "allowed" }, { id: "private", state: "ownerCanAdd" }, { id: "cluster", state: "ownerCanAdd" }] }, "New agents"), /reach the internet, but not their private network/);
});
