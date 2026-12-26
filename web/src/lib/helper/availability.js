import { api } from "../api.js";

let availability = null;
let request = null;
const listeners = new Set();

function emit() {
  for (const listener of listeners) listener();
}

export function getHelperAvailability() {
  return availability;
}

export function subscribeHelperAvailability(listener) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function refreshHelperAvailability() {
  if (request) return request;
  request = api.getHelper().then((next) => {
    availability = next;
    emit();
    return next;
  }).catch(() => availability).finally(() => { request = null; });
  return request;
}

if (typeof window !== "undefined") {
  window.addEventListener("focus", refreshHelperAvailability);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") refreshHelperAvailability();
  });
  window.addEventListener("helper-settings-saved", refreshHelperAvailability);
}
