import { useCallback, useSyncExternalStore } from "react";

/** From this width the app has room for a permanent menu and side columns. */
export const DESKTOP = "(min-width: 64rem)";

/** Whether a media query matches; false where there is no window to measure. */
export function useMediaQuery(query: string): boolean {
  const subscribe = useCallback(
    (onChange: () => void) => {
      const list = window.matchMedia?.(query);
      list?.addEventListener("change", onChange);
      return () => list?.removeEventListener("change", onChange);
    },
    [query],
  );
  return useSyncExternalStore(subscribe, () => window.matchMedia?.(query)?.matches ?? false);
}
