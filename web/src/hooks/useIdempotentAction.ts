import { useCallback, useRef, useState } from "react";

import { useConnectivity } from "../app/contexts";
import { ActionKey, runWithKey } from "../lib/idempotency";
import { describeWriteError, type WriteFailure } from "../lib/outcomes";
import { useRetryCountdown } from "./useRetryCountdown";

export interface IdempotentAction<A extends unknown[], T> {
  /** Runs the action; a retry with the same arguments reuses the Idempotency-Key. */
  run: (...args: A) => Promise<T | undefined>;
  pending: boolean;
  failure: WriteFailure | null;
  /** Seconds left before a rate-limited action may run again. */
  retryIn: number;
  /** False while offline, pending or rate limited: bind it to the submit button. */
  canRun: boolean;
  reset: () => void;
}

/**
 * One user action that writes through an Idempotency-Key route (UFS §2.4).
 * The key is created on the first attempt, kept across retries after a lost
 * response, and discarded once the server gives a final answer or the
 * arguments change.
 */
export function useIdempotentAction<A extends unknown[], T>(
  action: (idempotencyKey: string, ...args: A) => Promise<T>,
): IdempotentAction<A, T> {
  const key = useRef(new ActionKey());
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<WriteFailure | null>(null);
  const [failedAt, setFailedAt] = useState(0);
  const { writesDisabled } = useConnectivity();
  const retryIn = useRetryCountdown(failure?.retryAfterSeconds, failedAt);

  const run = useCallback(
    async (...args: A) => {
      setPending(true);
      setFailure(null);
      try {
        return await runWithKey(key.current, (idempotencyKey) => action(idempotencyKey, ...args), JSON.stringify(args));
      } catch (error) {
        setFailure(describeWriteError(error));
        setFailedAt(Date.now());
        return undefined;
      } finally {
        setPending(false);
      }
    },
    [action],
  );

  const reset = useCallback(() => {
    key.current = new ActionKey();
    setFailure(null);
  }, []);

  return { run, pending, failure, retryIn, canRun: !pending && !writesDisabled && retryIn === 0, reset };
}
