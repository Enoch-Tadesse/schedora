import { useEffect, useState } from "react";

/**
 * Counts down a Retry-After value one second at a time (UFS §2.3, 429).
 * Returns the seconds left; the action stays disabled while it is above zero.
 * Pass a new `startedAt` to restart the countdown for a new 429.
 */
export function useRetryCountdown(seconds: number | undefined, startedAt: number): number {
  const [now, setNow] = useState(() => Date.now());
  const total = seconds ?? 0;
  const elapsed = Math.max(0, now - startedAt) / 1000;
  const remaining = total > 0 ? Math.max(0, Math.ceil(total - elapsed)) : 0;

  useEffect(() => {
    if (total <= 0) {
      return;
    }
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [total, startedAt]);

  return remaining;
}
