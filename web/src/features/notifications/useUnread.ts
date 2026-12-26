import { useQuery } from "@tanstack/react-query";

import { notificationApi } from "../../lib/notificationApi";

export const INBOX_KEY = ["me", "notifications"] as const;

/** Unread count next to Inbox in the menu; read again each time the menu opens. */
export function useUnread(enabled: boolean): number {
  return useQuery({ queryKey: [...INBOX_KEY, "unread"], queryFn: notificationApi.unread, enabled, staleTime: 0 }).data ?? 0;
}
