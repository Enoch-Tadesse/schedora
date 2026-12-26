import { describe, expect, it } from "vitest";

import type { ProviderBooking } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { dayActions, earliestEnd, missedConsequences } from "./dayWindows";

const START = Date.parse("2026-06-02T07:00:00Z");
const MINUTE = 60_000;

function data(booking: Record<string, unknown> = {}, change: Record<string, unknown> = {}): ProviderBooking {
  return {
    booking: {
      status: "confirmed",
      arrived_at: null,
      open_report: false,
      payment_status: "not_required",
      appointment: { start: new Date(START).toISOString(), end: new Date(START + 45 * MINUTE).toISOString() },
      ...booking,
    },
    grace_minutes: 15,
    has_account: true,
    ...change,
  } as unknown as ProviderBooking;
}
const at = (minute: number, booking?: Record<string, unknown>) => dayActions(data(booking), START + minute * MINUTE);

describe("day actions", () => {
  it("opens and closes each action at its documented minute", () => {
    expect(at(-61)).toEqual([]);
    expect(at(-60)).toEqual(["arrived"]);
    expect(at(0)).toEqual(["arrived", "complete"]);
    expect(at(14)).toEqual(["arrived", "complete"]);
    expect(at(15)).toEqual(["arrived", "complete", "missed"]);
    expect(at(45)).toEqual(["complete", "missed"]);
    expect(at(45 + 24 * 60)).toEqual(["complete"]);
    expect(at(45 + 48 * 60)).toEqual([]);
  });

  it("offers a late outcome only after the arrival, and no no-show during a report", () => {
    expect(at(15, { arrived_at: "2026-06-02T07:14:00Z" })).toEqual(["complete", "late", "missed"]);
    expect(at(14, { arrived_at: "2026-06-02T07:14:00Z" })).toEqual(["complete"]);
    expect(at(20, { open_report: true })).toEqual(["arrived", "complete"]);
    expect(at(20, { status: "completed" })).toEqual([]);
  });

  it("rounds the earliest new end up to a whole minute", () => {
    expect(earliestEnd(START)).toBe(START + 5 * MINUTE);
    expect(earliestEnd(START + 1)).toBe(START + 6 * MINUTE);
  });

  it("names only the consequences that apply", () => {
    expect(missedConsequences(data())).toBe(messages.missedStrike);
    expect(missedConsequences(data({}, { has_account: false }))).toBe(messages.missedWalkIn);
    expect(missedConsequences(data({ payment_status: "paid" }))).toBe(`${messages.missedStrike} ${messages.missedDeposit}`);
  });
});
