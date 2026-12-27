import { useEffect, useSyncExternalStore } from "react";
import { getHelperAvailability, refreshHelperAvailability, subscribeHelperAvailability } from "../../lib/helper/availability.js";

export function useHelperAvailability() {
  const availability = useSyncExternalStore(subscribeHelperAvailability, getHelperAvailability, getHelperAvailability);
  useEffect(() => { void refreshHelperAvailability(); }, []);
  return { availability, refresh: refreshHelperAvailability };
}

export function helperCanBeOpened(availability, isAdmin) {
  return Boolean(availability && (availability.available || availability.reason !== "not_configured" || isAdmin));
}
