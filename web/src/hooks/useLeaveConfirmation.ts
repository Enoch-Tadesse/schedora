import { useEffect } from "react";

import { useFormGuard } from "../app/contexts";

/**
 * While `dirty` is true the browser asks before the page unloads (UFS §2.6),
 * and the app treats the screen as a form screen (no update notice, GLB-05).
 */
export function useLeaveConfirmation(dirty: boolean): void {
  const guard = useFormGuard();
  const register = guard?.register;

  useEffect(() => {
    if (!dirty) {
      return;
    }
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      // Older browsers need a return value to show the prompt.
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    const unregister = register?.();
    return () => {
      window.removeEventListener("beforeunload", onBeforeUnload);
      unregister?.();
    };
  }, [dirty, register]);
}
