import { describe, expect, it } from "vitest";

import { ApiError, NetworkError } from "./api";
import { classifyError, describeReadError, describeWriteError } from "./outcomes";

describe("outcome mapping (UFS §2.3)", () => {
  it.each([
    [new ApiError(401, "UNAUTHENTICATED", "Sign in"), "auth"],
    [new ApiError(401, "SESSION_REVOKED", "Revoked"), "auth"],
    [new ApiError(401, "MFA_REQUIRED", "Verify"), "auth"],
    [new ApiError(404, "NOT_FOUND", "Missing"), "not-found"],
    [new ApiError(426, "CLIENT_VERSION_UNSUPPORTED", "Update"), "update-required"],
    [new ApiError(429, "RATE_LIMITED", "Slow down", undefined, 12), "rate-limited"],
    [new ApiError(500, "INTERNAL_ERROR", "internal server error"), "server"],
    [new ApiError(503, "SERVICE_UNAVAILABLE", "Down"), "offline"],
    [new NetworkError("offline"), "offline"],
    [new NetworkError("timeout"), "timeout"],
    [new ApiError(409, "BOOKING_CHANGED", "Changed"), "conflict"],
    [new ApiError(400, "VALIDATION_FAILED", "Bad", { fields: { name: "required" } }), "invalid"],
    [new Error("boom"), "server"],
  ])("%s is %s", (error, kind) => {
    expect(classifyError(error).kind).toBe(kind);
  });

  it("maps reads to the global pages", () => {
    expect(describeReadError(new ApiError(404, "NOT_FOUND", "x"))).toEqual({ view: "not-found" });
    expect(describeReadError(new ApiError(426, "CLIENT_VERSION_UNSUPPORTED", "x"))).toEqual({
      view: "update-required",
    });
    expect(describeReadError(new ApiError(502, "INTERNAL_ERROR", "x", undefined, undefined, "req-1"))).toEqual({
      view: "server-error",
      requestId: "req-1",
    });
    expect(describeReadError(new ApiError(503, "SERVICE_UNAVAILABLE", "x"))).toEqual({ view: "offline" });
  });

  it("maps writes to inline messages", () => {
    expect(describeWriteError(new ApiError(404, "NOT_FOUND", "x"))).toEqual({
      message: "This item is no longer available",
      refresh: true,
    });
    expect(describeWriteError(new ApiError(500, "INTERNAL_ERROR", "x")).message).toBe(
      "Something went wrong. Check before trying again.",
    );
    expect(describeWriteError(new ApiError(429, "RATE_LIMITED", "x", undefined, 7))).toEqual({
      message: "Too many attempts. Try again in 7 seconds.",
      retryAfterSeconds: 7,
    });
    expect(describeWriteError(new ApiError(409, "BOOKING_CHANGED", "x"))).toEqual({
      message: "This booking changed",
      refresh: true,
    });
    expect(
      describeWriteError(new ApiError(400, "VALIDATION_FAILED", "Check the fields", { fields: { name: "required" } })),
    ).toEqual({ message: "Check the fields", fields: { name: "required" } });
  });
});
