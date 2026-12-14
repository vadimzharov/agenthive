// Resource fields are always submitted as the form currently displays them:
// unchanged values remain overrides, while clearing one sends an empty string
// so the server can fall through to fleet and definition defaults.
export function resourcePayload(form) {
  return {
    resourceRequestsCpu: form.resourceRequestsCpu || "",
    resourceRequestsMemory: form.resourceRequestsMemory || "",
    resourceLimitsCpu: form.resourceLimitsCpu || "",
    resourceLimitsMemory: form.resourceLimitsMemory || "",
  };
}
