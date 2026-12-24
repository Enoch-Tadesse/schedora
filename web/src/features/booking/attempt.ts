// The booking request whose outcome is still unknown (BKG-05). It lives in
// memory only: after a refresh the key is gone and the customer is sent to My
// bookings first (UFS §6.3).

import type { Booking, CreateBookingRequest } from "../../lib/bookingApi";
import { bookingApi } from "../../lib/bookingApi";
import { ActionKey, runWithKey } from "../../lib/idempotency";

export interface AttemptSummary {
  providerName: string;
  serviceName: string;
  staffName: string;
  attendeeName: string;
  timeZone: string;
}

export interface Attempt {
  userId: string;
  slug: string;
  request: CreateBookingRequest;
  summary: AttemptSummary;
  /** The review step's address, for conflicts and Back. */
  reviewPath: string;
}

interface Pending extends Attempt {
  key: ActionKey;
}

let pending: Pending | null = null;

function sameRequest(a: Attempt, b: Attempt): boolean {
  return a.userId === b.userId && JSON.stringify(a.request) === JSON.stringify(b.request);
}

/**
 * Sends a booking request. Confirming the same request again while its first
 * outcome is unknown reuses the key, so it can never book twice.
 */
export async function sendBooking(attempt: Attempt): Promise<Booking> {
  if (!pending || !sameRequest(pending, attempt)) {
    pending = { ...attempt, key: new ActionKey() };
  }
  const current = pending;
  try {
    return await runWithKey(current.key, (key) => bookingApi.create(current.request, key));
  } finally {
    // A final answer, good or bad, ends the attempt.
    if (!current.key.pending && pending === current) {
      pending = null;
    }
  }
}

/** The unresolved attempt of this account, or null after a refresh. */
export function pendingAttempt(userId: string | undefined): Attempt | null {
  return pending && pending.userId === userId ? pending : null;
}

export function clearAttempt(): void {
  pending = null;
}
