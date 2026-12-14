import { describe, expect, it } from "vitest";

import { ApiError, NetworkError } from "./api";
import { ActionKey, isRetryable, runWithKey } from "./idempotency";

describe("ActionKey", () => {
  it("reuses one key for every retry of the same action after a lost response", async () => {
    const key = new ActionKey();
    const seen: string[] = [];
    const attempt = (k: string) => {
      seen.push(k);
      return seen.length < 3 ? Promise.reject(new NetworkError("timeout")) : Promise.resolve("booked");
    };

    await expect(runWithKey(key, attempt)).rejects.toBeInstanceOf(NetworkError);
    await expect(runWithKey(key, attempt)).rejects.toBeInstanceOf(NetworkError);
    await expect(runWithKey(key, attempt)).resolves.toBe("booked");

    expect(new Set(seen).size).toBe(1);
    expect(key.pending).toBe(false);
  });

  it("starts a new key for the next action after success", async () => {
    const key = new ActionKey();
    const first = await runWithKey(key, async (k) => k);
    const second = await runWithKey(key, async (k) => k);
    expect(first).not.toBe(second);
  });

  it.each([
    ["a server error", new ApiError(500, "INTERNAL_ERROR", "internal server error"), true],
    ["a rate limit", new ApiError(429, "RATE_LIMITED", "Slow down", undefined, 5), true],
    ["no response", new NetworkError("offline"), true],
    ["a conflict", new ApiError(409, "SLOT_UNAVAILABLE", "Taken"), false],
    ["a validation error", new ApiError(400, "VALIDATION_FAILED", "Bad"), false],
    ["a reused key", new ApiError(422, "IDEMPOTENCY_KEY_REUSED", "Reused"), false],
  ])("after %s keeps the key: %s", async (_name, error, keeps) => {
    const key = new ActionKey();
    const used: string[] = [];
    await expect(
      runWithKey(key, (k) => {
        used.push(k);
        return Promise.reject(error);
      }),
    ).rejects.toBe(error);
    expect(isRetryable(error)).toBe(keeps);
    expect(key.pending).toBe(keeps);
    const next = key.current();
    expect(next === used[0]).toBe(keeps);
  });
});
