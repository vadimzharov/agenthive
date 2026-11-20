import { useCallback, useEffect, useRef } from "react";
import { api } from "../lib/api";

const IDLE_INTERVAL = 5000;
const BUSY_INTERVAL = 2000;

/**
 * useInstancesPoll — unified background polling for the instance list.
 *
 * Replaces the ad-hoc busy-loop (App.jsx) and restart poll (AgentsPage)
 * with a single hook that:
 *
 *  - Polls at 5 s (idle) or 2 s (busy). "Busy" = any instance with
 *    phase Provisioning/Updating/Deleting, a Running step, or
 *    `restarting` set.
 *  - Guards against overlapping requests (in-flight flag).
 *  - Trailing refresh: if `refresh()` is called while a request is in
 *    flight, a pending flag is set; when the current request settles,
 *    one more fetch fires immediately.
 *  - Sequence number: drops stale responses (after unmount / visibility pause).
 *  - Pauses when the tab is hidden; immediate refresh on visible.
 *  - Logs at most once per failure streak (reset on next success).
 *  - Tracks "has loaded once" internally (no external initialLoadDone needed).
 *
 * @param {function} setInstances    — setState for the instances array
 * @param {function} setInstancesError — setState for the error string
 * @param {function} setInstancesLoading — setState for the loading flag
 * @param {function} getBusy         — callback(instances) → boolean
 * @returns {function} refresh — call to trigger a manual refresh
 */
export function useInstancesPoll(setInstances, setInstancesError, setInstancesLoading, getBusy) {
  const seq = useRef(0);
  const inFlight = useRef(false);
  const pending = useRef(false);
  const timer = useRef(null);
  const mounted = useRef(true);
  const getBusyRef = useRef(getBusy);
  getBusyRef.current = getBusy;

  // Has the hook ever completed a successful fetch?
  const hasLoaded = useRef(false);

  // Log at most once per failure streak.
  const errorLogged = useRef(false);

  // Last good instance list, used to keep the interval correct on failure.
  const lastGood = useRef([]);

  // The internal fetch function, stored in a ref so the trailing-refresh
  // callback can call it without creating a circular dependency.
  const fetchFn = useRef(null);

  useEffect(() => {
    let cancelled = false;

    const doFetch = async () => {
      const s = ++seq.current;
      inFlight.current = true;
      try {
        const list = await api.listInstances();
        if (seq.current === s && mounted.current && !cancelled) {
          setInstances(list || []);
          setInstancesError("");
          setInstancesLoading(false);
          hasLoaded.current = true;
          errorLogged.current = false;
          lastGood.current = list || [];
          // Re-schedule based on new data.
          schedule(list || []);
        }
      } catch (err) {
        if (mounted.current && !cancelled) {
          setInstancesLoading(false);
          if (!hasLoaded.current) {
            setInstancesError(err.message);
          }
          // 401 → redirect to login, 403 → permission denied
          if (err.status === 401) {
            window.dispatchEvent(new CustomEvent("auth-401"));
          } else if (err.status === 403) {
            window.dispatchEvent(new CustomEvent("auth-403", { detail: err.message }));
          }
          if (!errorLogged.current) {
            errorLogged.current = true;
            console.warn("[useInstancesPoll] poll failed:", err.message);
          }
          // Keep the timer running using the last good list (or idle).
          schedule(lastGood.current);
        }
      } finally {
        inFlight.current = false;
        // Trailing refresh — only if still visible.
        if (pending.current && !cancelled && document.visibilityState !== "hidden") {
          pending.current = false;
          doFetch();
        }
      }
    };

    fetchFn.current = doFetch;

    const schedule = (insts) => {
      if (timer.current) {
        clearInterval(timer.current);
        timer.current = null;
      }
      if (!mounted.current || cancelled) return;
      if (document.visibilityState === "hidden") return;
      const interval = getBusyRef.current(insts) ? BUSY_INTERVAL : IDLE_INTERVAL;
      timer.current = setInterval(() => {
        if (!inFlight.current) {
          doFetch();
        }
      }, interval);
    };

    // Fetch immediately, then schedule the interval.
    doFetch();

    return () => {
      cancelled = true;
      if (timer.current) {
        clearInterval(timer.current);
        timer.current = null;
      }
    };
  }, [setInstances, setInstancesError, setInstancesLoading]);

  // Exposed refresh — coalesces with the poll via in-flight guard.
  const refresh = useCallback(() => {
    if (!mounted.current) return;
    if (inFlight.current) {
      pending.current = true;
      return;
    }
    fetchFn.current?.();
  }, []);

  // Visibility handling.
  useEffect(() => {
    const handleVisibility = () => {
      if (document.visibilityState === "hidden") {
        // Pause polling.
        if (timer.current) {
          clearInterval(timer.current);
          timer.current = null;
        }
      } else {
        // Resume: immediate refresh, then restart poll.
        mounted.current = true;
        refresh();
      }
    };

    const handleFocus = () => {
      // User switched back to this window — refresh.
      refresh();
    };

    document.addEventListener("visibilitychange", handleVisibility);
    window.addEventListener("focus", handleFocus);
    return () => {
      document.removeEventListener("visibilitychange", handleVisibility);
      window.removeEventListener("focus", handleFocus);
    };
  }, [refresh]);

  // Cleanup on unmount.
  useEffect(() => {
    return () => {
      mounted.current = false;
    };
  }, []);

  return refresh;
}
