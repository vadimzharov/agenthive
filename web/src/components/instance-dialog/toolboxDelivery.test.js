import test from "node:test";
import assert from "node:assert/strict";
import { toolsDeliveryDefault } from "./toolboxDelivery.js";

test("uses toolbox delivery default from catalog", () => {
  assert.equal(toolsDeliveryDefault([{ id: "toolbox", settings: [{ key: "delivery", default: "image-volume" }] }]), "image-volume");
  assert.equal(toolsDeliveryDefault([{ id: "toolbox", settings: [{ key: "delivery", default: "copy" }] }]), "copy");
  assert.equal(toolsDeliveryDefault([]), "copy");
});

test("template payload omits an untouched default but keeps selected delivery", async () => {
  const { omitUnchosenTemplateDelivery } = await import("./toolboxDelivery.js");
  assert.deepEqual(omitUnchosenTemplateDelivery({ toolbox: { delivery: "image-volume" } }, { defaultMode: "image-volume" }), { toolbox: {} });
  assert.deepEqual(omitUnchosenTemplateDelivery({ toolbox: { delivery: "image-volume" } }, { defaultMode: "image-volume", touched: true }), { toolbox: { delivery: "image-volume" } });
  assert.deepEqual(omitUnchosenTemplateDelivery({ toolbox: { delivery: "copy" } }, { defaultMode: "image-volume" }), { toolbox: { delivery: "copy" } });
});
