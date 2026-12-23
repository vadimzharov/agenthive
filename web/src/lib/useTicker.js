import { useEffect, useState } from "react";

export function useTicker(active, intervalMs = 1000) {
  const [, setNow] = useState(0);

  useEffect(() => {
    if (!active) return undefined;

    let timer;
    const syncTimer = () => {
      if (document.visibilityState === "visible") {
        if (!timer) timer = setInterval(() => setNow(Date.now()), intervalMs);
      } else if (timer) {
        clearInterval(timer);
        timer = undefined;
      }
    };

    document.addEventListener("visibilitychange", syncTimer);
    syncTimer();
    return () => {
      document.removeEventListener("visibilitychange", syncTimer);
      if (timer) clearInterval(timer);
    };
  }, [active, intervalMs]);
}
