import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";

import { refreshDevice } from "../../lib/push";
import { INBOX_KEY } from "./useUnread";

/** Keeps this browser's subscription current and opens what is tapped in a notification. */
export function useDevicePush(userId: string | undefined) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  useEffect(() => {
    if (userId) {
      // Failing costs nothing now: the next visit tries again.
      refreshDevice().catch(() => undefined);
    }
  }, [userId]);

  useEffect(() => {
    if (!("serviceWorker" in navigator)) {
      return;
    }
    const onMessage = (event: MessageEvent) => {
      const data = event.data as { type?: unknown; path?: unknown } | null;
      if (data?.type === "OPEN" && typeof data.path === "string" && /^\/(?![/\\])/.test(data.path)) {
        navigate(data.path);
        void queryClient.invalidateQueries({ queryKey: INBOX_KEY });
      }
    };
    navigator.serviceWorker.addEventListener("message", onMessage);
    return () => navigator.serviceWorker.removeEventListener("message", onMessage);
  }, [navigate, queryClient]);
}
