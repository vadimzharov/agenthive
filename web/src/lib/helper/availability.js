import { api } from "../api.js";

let availability = null;
let request = null;
let refreshAfterCurrent = false;
let trailingRequest = null;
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

export function refreshHelperAvailability({ afterCurrent = false } = {}) {
  if (request) {
    const currentRequest = request;
    if (!afterCurrent) return currentRequest;
    refreshAfterCurrent = true;
    return currentRequest.then(() => trailingRequest || availability);
  }
  trailingRequest = null;
  request = api.getHelper().then((next) => {
    availability = next;
    emit();
    return next;
  }).catch(() => availability).finally(() => {
    request = null;
    if (refreshAfterCurrent) {
      refreshAfterCurrent = false;
      trailingRequest = refreshHelperAvailability();
    }
  });
  return request;
}

if (typeof window !== "undefined") {
  window.addEventListener("focus", refreshHelperAvailability);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") refreshHelperAvailability();
  });
  window.addEventListener("helper-settings-saved", () => refreshHelperAvailability({ afterCurrent: true }));
}
