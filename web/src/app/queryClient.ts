import { QueryClient } from "@tanstack/react-query";

import { isRetryable } from "../lib/idempotency";
import { classifyError } from "../lib/outcomes";

const MAX_READ_RETRIES = 2;

/**
 * Query defaults for the shared rules: reads retry only failures that may pass
 * (no response, 5xx), never 4xx; writes never retry on their own (UFS §2.4);
 * data is refreshed when the connection returns (GLB-03).
 */
export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 30_000,
        refetchOnReconnect: true,
        retry: (failureCount, error) => {
          const kind = classifyError(error).kind;
          if (kind === "offline" || kind === "rate-limited") {
            return false;
          }
          return isRetryable(error) && failureCount < MAX_READ_RETRIES;
        },
      },
      mutations: {
        retry: false,
      },
    },
  });
}
