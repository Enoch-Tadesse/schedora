import type { ProviderBooking } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;

export type DayAction = "arrived" | "late" | "complete" | "missed";

/** What can be recorded about a booking now (UFS PRV-05, TSP §5.5). The server decides; this only shapes the screen. */
export function dayActions(data: ProviderBooking, now: number): DayAction[] {
  const b = data.booking;
  if (b.status !== "confirmed") {
    return [];
  }
  const start = Date.parse(b.appointment.start);
  const end = Date.parse(b.appointment.end);
  const late = start + data.grace_minutes * MINUTE;
  const actions: Array<[DayAction, boolean]> = [
    ["arrived", b.arrived_at === null && now >= start - HOUR && now < end],
    ["complete", now >= start && now < end + 48 * HOUR],
    ["late", b.arrived_at !== null && now >= late && now < end],
    ["missed", !b.open_report && now >= late && now < end + 24 * HOUR],
  ];
  return actions.filter(([, open]) => open).map(([action]) => action);
}

/** The earliest whole minute a shortened service may end: five minutes from now. */
export function earliestEnd(now: number): number {
  return Math.ceil((now + 5 * MINUTE) / MINUTE) * MINUTE;
}

/** What marking a booking as missed does to the customer. */
export function missedConsequences(data: ProviderBooking): string {
  // Only a walk-in that nobody has claimed has no account behind it.
  const strike = data.claimable ? messages.missedWalkIn : messages.missedStrike;
  return data.booking.payment_status === "paid" ? `${strike} ${messages.missedDeposit}` : strike;
}
