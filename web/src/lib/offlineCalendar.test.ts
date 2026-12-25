import { expect, it } from "vitest";

import type { Calendar, CalendarBooking } from "./bookingApi";
import { mayKeep, toSaved, type SavedCalendar } from "./offlineCalendar";

const DAY = 24 * 60 * 60_000;
const span = { start: "2026-06-02T07:00:00Z", end: "2026-06-02T07:45:00Z" };
const item: CalendarBooking = {
  id: "bkg_1", version: 1, status: "confirmed", staff_id: "stf_1", appointment: span, staff_blocked: span, service_name: "Haircut",
  attendee: { display_name: "Abebe", phone_e164: "+251911000333", phone_verified: true },
  payment_status: "not_required", open_report: false, reminder_undelivered: true, customer_unreachable: true, created_by_role: "customer",
  override_reason: "Call +251911000444 first",
};
const calendar: Calendar = {
  time_zone: "Africa/Addis_Ababa", staff: [{ id: "stf_1", display_name: "Hana" }], items: [item], working: [],
  time_off: [{ id: "tof_1", staff_id: "stf_1", kind: "leave", during: span, reason: "Surgery", holiday_id: null }],
  generated_at: "2026-06-02T07:00:00Z",
};
const saved: SavedCalendar = { providerId: "prv_1", providerName: "Selam", userId: "usr_1", mode: "day", dates: ["2026-06-02"], calendar, savedAt: 1000 };

it("stores names, services and times, but no phone number or private reason", () => {
  // As if the API sent more than the contract says today.
  const extra = { ...item, note: "+251911000555" } as CalendarBooking;
  const text = JSON.stringify(toSaved({ ...saved, calendar: { ...calendar, items: [extra] } }));
  expect(text).toContain("Abebe");
  expect(text).toContain("Haircut");
  expect(text).toContain("leave");
  expect(text).not.toMatch(/\+251|Surgery/);
});

it("belongs to one account and its businesses, for seven days", () => {
  expect(mayKeep(saved, "usr_1", ["prv_1"], 1000 + 7 * DAY - 1)).toBe(true);
  expect(mayKeep(saved, "usr_1", ["prv_1"], 1000 + 7 * DAY)).toBe(false);
  expect(mayKeep(saved, "usr_2", ["prv_1"], 1000)).toBe(false);
  expect(mayKeep(saved, "usr_1", ["prv_2"], 1000)).toBe(false);
  // Before the businesses are known, the account decides.
  expect(mayKeep(saved, "usr_1", null, 1000)).toBe(true);
  expect(mayKeep(saved, "usr_2", null, 1000)).toBe(false);
});
