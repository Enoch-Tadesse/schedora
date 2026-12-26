import { describe, expect, it } from "vitest";

import { ApiError, NetworkError, type ErrorCode } from "../../lib/api";
import { messages } from "../../lib/messages";
import { bookingFailure, quoteFailure } from "./outcome";

const ctx = { slug: "bole-hair", attendeeName: "Selam" };
const fail = (status: number, code: string, details?: Record<string, unknown>, retry?: number) =>
  new ApiError(status, code as ErrorCode, "server text", details, retry);

describe("bookingFailure (UFS J-C04)", () => {
  it.each([
    ["SLOT_UNAVAILABLE", 409, messages.slotTaken],
    ["NOTICE_TOO_SHORT", 422, messages.noticeTooShort],
    ["BEYOND_MAX_ADVANCE", 422, messages.beyondMaxAdvance],
    ["OUTSIDE_WORKING_HOURS", 422, messages.outsideWorkingHours],
    ["STAFF_NOT_ELIGIBLE", 422, messages.staffNotEligible],
  ])("%s returns to the time step with the reason", (code, status, message) => {
    expect(bookingFailure(fail(status, code), ctx)).toEqual({ go: "time", message });
  });

  it("sends an unbookable service back to the service step", () => {
    expect(bookingFailure(fail(422, "SERVICE_NOT_BOOKABLE"), ctx)).toMatchObject({ go: "service" });
  });

  it.each(["POLICY_CHANGED", "PRICE_CHANGED"])("%s asks for the new terms", (code) => {
    expect(bookingFailure(fail(409, code), ctx)).toEqual({ go: "terms" });
  });

  it.each([
    ["PENDING_LIMIT_REACHED", 422, "/bookings"],
    ["DEPOSIT_REQUIRED", 422, "/p/bole-hair"],
    ["ACCOUNT_UNDER_REVIEW", 422, "/account"],
    ["VERIFIED_PHONE_REQUIRED", 422, "/account"],
    ["PROVIDER_NOT_BOOKABLE", 409, "/p/bole-hair"],
  ])("%s stays and links to %s", (code, status, to) => {
    expect(bookingFailure(fail(status, code), ctx)).toMatchObject({ go: "stay", limit: { link: { to } } });
  });

  it("names the limit that was reached", () => {
    const text = (details?: Record<string, unknown>) => {
      const f = bookingFailure(fail(422, "BOOKING_CAP_REACHED", details), ctx);
      return f.go === "stay" ? f.limit.message : "";
    };
    expect(text({ cap: "day", limit: 4 })).toBe("You can book 4 appointments on one day.");
    expect(text({ cap: "provider", limit: 2 })).toBe("You can have 2 upcoming bookings at this business at a time.");
    expect(text()).toBe(messages.capReached);
  });

  it("names the attendee and links the other booking on an overlap", () => {
    expect(bookingFailure(fail(409, "ATTENDEE_OVERLAP", { booking_id: "bkg_9" }), ctx)).toEqual({
      go: "stay",
      limit: {
        message: "Selam already has an appointment at this time",
        link: { to: "/bookings/bkg_9", label: messages.viewThatBooking },
        chooseTime: true,
      },
    });
  });

  it.each([new NetworkError("timeout"), new NetworkError("offline"), fail(500, "INTERNAL_ERROR"), fail(503, "SERVICE_UNAVAILABLE")])(
    "treats %s as an unknown outcome for a booking, and as a retry for a quote",
    (error) => {
      expect(bookingFailure(error, ctx)).toEqual({ go: "unknown" });
      expect(quoteFailure(error, ctx)).toMatchObject({ go: "stay", retry: true });
    },
  );

  it("keeps a rate limit on the page with its countdown", () => {
    expect(bookingFailure(fail(429, "RATE_LIMITED", undefined, 12), ctx)).toMatchObject({ go: "stay", retryAfterSeconds: 12 });
  });
});
