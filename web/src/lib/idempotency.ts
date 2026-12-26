// One Idempotency-Key per user action (UFS §2.4, TSP §5.6): created on the
// first attempt, reused on every retry so a lost response returns the original
// result, and discarded once the action succeeds or fails for good.

import { ApiError, NetworkError } from "./api";

function newKey(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/**
 * True when retrying the same action could still succeed, so its key must be
 * kept: no response at all, a timeout, a rate limit, or a server failure.
 * Anything else (2xx, 409, 422, 404, ...) is a final answer.
 */
export function isRetryable(error: unknown): boolean {
  if (error instanceof NetworkError) {
    return true;
  }
  if (error instanceof ApiError) {
    return error.status === 429 || error.status >= 500;
  }
  return false;
}

export class ActionKey {
  private key: string | null = null;
  private content = "";

  /**
   * The key for the current attempt; the same value until settled. The server
   * refuses a key that comes back with another body, so an unanswered attempt
   * whose content has been edited since is a new action.
   */
  current(content = ""): string {
    if (!this.key || this.content !== content) {
      this.key = newKey();
      this.content = content;
    }
    return this.key;
  }

  /** Call with the outcome of an attempt. Keeps the key only for a retryable failure. */
  settle(error?: unknown): void {
    if (error === undefined || !isRetryable(error)) {
      this.key = null;
    }
  }

  get pending(): boolean {
    return this.key !== null;
  }
}

/** Runs one attempt of an action with its key, settling the key from the outcome. */
export async function runWithKey<T>(
  key: ActionKey,
  attempt: (idempotencyKey: string) => Promise<T>,
  content?: string,
): Promise<T> {
  try {
    const result = await attempt(key.current(content));
    key.settle();
    return result;
  } catch (error) {
    key.settle(error);
    throw error;
  }
}
