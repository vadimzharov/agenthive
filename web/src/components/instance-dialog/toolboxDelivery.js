export function toolsDeliveryDefault(catalog = []) {
  const setting = catalog.find((capability) => capability.id === "toolbox")?.settings?.find((item) => item.key === "delivery");
  return setting?.default === "image-volume" ? "image-volume" : "copy";
}

export function omitUnchosenTemplateDelivery(capabilities, { defaultMode, baseline = {}, touched = false } = {}) {
  const result = structuredClone(capabilities || {});
  const delivery = result.toolbox?.delivery;
  if (!touched && !Object.hasOwn(baseline.toolbox || {}, "delivery") && delivery === defaultMode) {
    delete result.toolbox.delivery;
  }
  return result;
}
