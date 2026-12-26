// Where each quote and booking failure leads (UFS J-C04).

import { ApiError, NetworkError } from "../../lib/api";
import { fillMessage, messages } from "../../lib/messages";
import { describeWriteError } from "../../lib/outcomes";

export interface LimitMessage {
  message: string;
  link?: { to: string; label: string };
  /** Offers "Choose another time". */
  chooseTime?: boolean;
}

export type BookingFailure =
  | { go: "time" | "service"; message: string }
  | { go: "terms" }
  | { go: "unknown" }
  | { go: "stay"; limit: LimitMessage; retryAfterSeconds?: number; retry?: boolean };

export interface FailureContext {
  slug: string;
  attendeeName: string;
}

export const timing: Record<string, string> = {
  SLOT_UNAVAILABLE: messages.slotTaken,
  NOTICE_TOO_SHORT: messages.noticeTooShort,
  BEYOND_MAX_ADVANCE: messages.beyondMaxAdvance,
  OUTSIDE_WORKING_HOURS: messages.outsideWorkingHours,
  STAFF_NOT_ELIGIBLE: messages.staffNotEligible,
};

function capMessage(details: Record<string, unknown> | undefined): string {
  const limit = typeof details?.["limit"] === "number" ? details["limit"] : null;
  if (limit === null) {
    return messages.capReached;
  }
  return fillMessage(details?.["cap"] === "day" ? messages.capPerDay : messages.capPerBusiness, { limit });
}

/** True when the booking may or may not exist: no answer, or a server failure. */
export function isUnknownOutcome(error: unknown): boolean {
  return error instanceof NetworkError || (error instanceof ApiError && error.status >= 500);
}

export function bookingFailure(error: unknown, ctx: FailureContext): BookingFailure {
  if (isUnknownOutcome(error)) {
    return { go: "unknown" };
  }
  const page = `/p/${encodeURIComponent(ctx.slug)}`;
  const stay = (message: string, link?: LimitMessage["link"]): BookingFailure => ({ go: "stay", limit: { message, link } });
  if (error instanceof ApiError) {
    const reason = timing[error.code];
    if (reason) {
      return { go: "time", message: reason };
    }
    switch (error.code) {
      case "SERVICE_NOT_BOOKABLE":
        return { go: "service", message: messages.serviceNotBookable };
      case "POLICY_CHANGED":
      case "PRICE_CHANGED":
        return { go: "terms" };
      case "ATTENDEE_OVERLAP": {
        const other = error.details?.["booking_id"];
        return {
          go: "stay",
          limit: {
            message: fillMessage(messages.attendeeOverlap, { attendee: ctx.attendeeName }),
            link:
              typeof other === "string"
                ? { to: `/bookings/${encodeURIComponent(other)}`, label: messages.viewThatBooking }
                : undefined,
            chooseTime: true,
          },
        };
      }
      case "PROVIDER_NOT_BOOKABLE":
        return stay(messages.providerNotBookable, { to: page, label: messages.backToBusiness });
      case "PENDING_LIMIT_REACHED":
        return stay(messages.pendingLimit, { to: "/bookings", label: messages.myBookings });
      case "BOOKING_CAP_REACHED":
        return stay(capMessage(error.details));
      case "DEPOSIT_REQUIRED":
        return stay(messages.depositNeeded, { to: page, label: messages.seeDepositServices });
      case "ACCOUNT_UNDER_REVIEW":
        return stay(messages.underReview, { to: "/account", label: messages.openAccount });
      case "VERIFIED_PHONE_REQUIRED":
        return stay(messages.phoneNeeded, { to: "/account", label: messages.linkTelegram });
      case "NOT_FOUND":
        return stay(messages.itemGone, { to: page, label: messages.backToBusiness });
    }
  }
  const f = describeWriteError(error);
  return { go: "stay", limit: { message: f.message }, retryAfterSeconds: f.retryAfterSeconds };
}

/** The same for a quote: nothing was requested, so a lost answer is only a retry. */
export function quoteFailure(error: unknown, ctx: FailureContext): BookingFailure {
  if (isUnknownOutcome(error)) {
    return { go: "stay", limit: { message: messages.quoteFailed }, retry: true };
  }
  return bookingFailure(error, ctx);
}
