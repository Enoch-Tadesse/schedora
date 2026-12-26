// What the manage link pages share (MNG-01 to MNG-04).

import type { ManagedBooking } from "../../lib/bookingApi";
import { rescheduleBlock } from "./bookingText";

export const managePath = (token: string) => `/m/${encodeURIComponent(token)}`;
export const manageKey = (token: string) => ["manage", token] as const;

/** Navigation state after a reschedule: the link that replaced the used one. */
export interface ManageState {
  newLink?: string;
}

export const isActive = (b: ManagedBooking | undefined) => b?.status === "pending" || b?.status === "confirmed";

export function managedBlock(b: ManagedBooking) {
  return rescheduleBlock({
    status: b.status,
    start: b.appointment.start,
    cutoffAt: b.cancellation_cutoff_at,
    left: b.reschedules_left,
  });
}
