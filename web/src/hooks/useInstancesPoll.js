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
 *
 * @param {function} setInstances    — setState for the instances array
 * @param {function} setInstancesError — setState for the error string
 * @param {function} setInstancesLoading — setState for the loading flag
 * @param {function} getBusy         — callback(instances) → boolean
 * @param {boolean}  initialLoadDone — true once the first load completed
 * @returns {function} refresh — call to trigger a manual refresh
 */
export function useInstancesPoll(setInstances, setInstancesError, setInstancesLoading, getBusy, initialLoadDone) {
  const seq = useRef(0);
  const inFlight = useRef(false);
  const pending = useRef(false);
  const timer = useRef(null);
  const mounted = useRef(true);
  const getBusyRef = useRef(getBusy);
  getBusyRef.current = getBusy;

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
          // Re-schedule based on new data.
          schedule(list || []);
        }
      } catch (err) {
        if (mounted.current && !cancelled) {
          if (!initialLoadDone) {
            setInstancesError(err.message);
          }
          console.warn("[useInstancesPoll] poll failed:", err.message);
          // Keep the timer running so we retry.
          schedule([]);
        }
      } finally {
        inFlight.current = false;
        // Trailing refresh.
        if (pending.current && !cancelled) {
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
      const interval = getBusyRef.current(insts) ? BUSY_INTERVAL : IDLE_INTERVAL;
      timer.current = setInterval(() => {
        if (!inFlight.current) {
          doFetch();
        }
      }, interval);
    };

    // Start polling.
    schedule([]);

    return () => {
      cancelled = true;
      if (timer.current) {
        clearInterval(timer.current);
        timer.current = null;
      }
    };
  }, [setInstances, setInstancesError, setInstancesLoading, initialLoadDone]);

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
