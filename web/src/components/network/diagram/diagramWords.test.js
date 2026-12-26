import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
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
  assert.deepEqual(linePlaces({ places: [{ kind: "cidr", value: "0.0.0.0/0", except: ["10/8", "192.168/16"], ports: ["TCP 4000"] }] }), ["0.0.0.0/0, except 2 ranges, TCP 4000"]);
  assert.match(howToChange({ state: "partly" }), /preset or ingress peer/);
  const states = ["allowed", "partly", "blocked", "ownerCanAdd", "problem"];
  for (const internet of states) for (const privateNet of states) for (const cluster of states) {
    const sentence = summarySentence({ out: [{ id: "internet", state: internet }, { id: "private", state: privateNet }, { id: "cluster", state: cluster }] });
    assert.match(sentence, /internet/);
    assert.match(sentence, /private network/);
    assert.match(sentence, /other apps in the cluster/);
    assert.match(sentence, /This agent/);
  }
  assert.match(summarySentence({ in: [{ id: "public", state: "problem" }], out: [] }, "New agents"), /Public hostnames will stop answering/);
});

test("every server network diagram reason has user-facing text", () => {
  const go = readFileSync(new URL("../../../../../internal/netdiagram/evaluate.go", import.meta.url), "utf8");
  for (const reason of ["open", "policy", "presets", "private-ranges", "pod-cidr", "cilium-entity", "build-ingress", "buildkit", "no-ingress-peer", "no-ports", "gateway", "ingress-peers"]) {
    assert.ok(go.includes(`\"${reason}\"`), `Go evaluator no longer declares ${reason}`);
    assert.notEqual(lineExplanation({ reason }), "The server did not provide an explanation for this rule.", `Missing explanation for ${reason}`);
  }
});
