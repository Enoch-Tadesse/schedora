import { formatWait } from "../lib/format";
import { fillMessage, messages } from "../lib/messages";
import type { WriteFailure } from "../lib/outcomes";
import { Button } from "./Button";
import { Notice } from "./Notice";

export interface ActionErrorProps {
  failure: WriteFailure | null;
  /** Seconds left on a 429, from useIdempotentAction or useRetryCountdown. Without it the first wait is shown. */
  retryIn?: number;
  /** Reloads the current list or record when the failure asks for it (404, 409 BOOKING_CHANGED). */
  onRefresh?: () => void;
}

/** A non-field write error, shown inline above the action (UFS §2.2, §2.3). */
export function ActionError({ failure, retryIn, onRefresh }: ActionErrorProps) {
  if (!failure || failure.updateRequired || failure.redirecting) {
    return null;
  }
  const message =
    failure.retryAfterSeconds !== undefined && retryIn !== undefined
      ? retryIn > 0
        ? fillMessage(messages.rateLimited, { wait: formatWait(retryIn) })
        : null
      : failure.message;
  if (!message) {
    return null;
  }
  return (
    <Notice
      tone="danger"
      role="alert"
      action={
        failure.refresh && onRefresh ? (
          <Button variant="secondary" onClick={onRefresh}>
            {messages.refresh}
          </Button>
        ) : undefined
      }
    >
      {message}
    </Notice>
  );
}
