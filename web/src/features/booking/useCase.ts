import { useCallback } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";

import { useTopMessage } from "../../app/contexts";
import { ApiError } from "../../lib/api";

/** Leaves a case form for its booking, with a message and fresh data. */
export function useCaseExit(bookingId: string) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showMessage } = useTopMessage();
  const detail = `/bookings/${encodeURIComponent(bookingId)}`;
  const refresh = useCallback(() => void queryClient.invalidateQueries({ queryKey: ["booking", bookingId] }), [queryClient, bookingId]);
  const exit = useCallback(
    (message?: string) => {
      if (message) {
        showMessage(message);
        refresh();
      }
      navigate(detail, { replace: true });
    },
    [detail, navigate, refresh, showMessage],
  );
  return { exit, refresh };
}

/** The message for an outcome that ends the form: nothing here can be sent any more. */
export function finalOutcome(error: unknown, texts: Partial<Record<string, string>>): string | undefined {
  return error instanceof ApiError ? texts[error.code] : undefined;
}
