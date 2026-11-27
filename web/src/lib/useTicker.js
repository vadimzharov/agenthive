import { useEffect, useState } from "react";

export function useTicker(active) {
  const [, setNow] = useState(0);

  useEffect(() => {
    if (!active) return undefined;

    let timer;
    const syncTimer = () => {
      if (document.visibilityState === "visible") {
        if (!timer) timer = setInterval(() => setNow(Date.now()), 1000);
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
  }, [active]);
}
