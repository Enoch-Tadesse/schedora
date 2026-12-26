import { describe, expect, it } from "vitest";

import type { Calendar, CalendarBooking } from "../../lib/bookingApi";
import { bookingFlags, bookingsOn, calendarDates, dayOffLabel, daySegments, gridHours, isDate, localTime, placeSegments, weekStart, zonedInstant } from "./calendar";

const ZONE = "Africa/Addis_Ababa";
const DAY = "2026-06-02";
/** Local time on DAY, or on another date. */
const t = (time: string, date = DAY) => new Date(zonedInstant(date, time, ZONE)).toISOString();
const during = (from: string, to: string) => ({ start: t(from), end: t(to) });

function booking(id: string, from: string, to: string, change: Partial<CalendarBooking> = {}): CalendarBooking {
  return {
    id,
    version: 1,
    status: "confirmed",
    staff_id: "stf_1",
    appointment: during(from, to),
    staff_blocked: during(from, to),
    service_name: "Haircut",
    attendee: { display_name: "Selam", phone_e164: null, phone_verified: false },
    payment_status: "not_required",
    open_report: false,
    reminder_undelivered: false,
    customer_unreachable: false,
    created_by_role: "owner",
    override_reason: null,
    ...change,
  };
}

function calendar(change: Partial<Calendar> = {}): Calendar {
  return {
    time_zone: ZONE,
    staff: [{ id: "stf_1", display_name: "Hana" }],
    items: [],
    time_off: [],
    working: [{ staff_id: "stf_1", during: during("09:00", "12:00") }],
    generated_at: t("08:00"),
    ...change,
  };
}

const show = (cal: Calendar, now = "08:00") =>
  daySegments(cal, "stf_1", DAY, Date.parse(t(now))).map(
    (s) => `${localTime(s.start, ZONE)}-${localTime(s.end, ZONE)} ${s.kind === "booking" ? s.booking.id : s.kind === "closed" ? s.label : "free"}`,
  );

describe("dates", () => {
  it("converts local times, also around a clock change", () => {
    expect(t("09:00")).toBe("2026-06-02T06:00:00.000Z");
    expect(new Date(zonedInstant("2026-03-29", "00:30", "Europe/Berlin")).toISOString()).toBe("2026-03-28T23:30:00.000Z");
    expect(new Date(zonedInstant("2026-03-29", "09:00", "Europe/Berlin")).toISOString()).toBe("2026-03-29T07:00:00.000Z");
  });

  it("starts weeks on Monday", () => {
    expect(weekStart("2026-06-07")).toBe("2026-06-01");
    expect(weekStart("2026-06-01")).toBe("2026-06-01");
    expect(calendarDates("2026-06-03", "week")).toHaveLength(7);
    expect(calendarDates("2026-06-03", "day")).toEqual(["2026-06-03"]);
  });

  it("refuses addresses that are not dates", () => {
    expect([null, "", "2026-13-01", "soon", "2026-06-02"].map(isDate)).toEqual([false, false, false, false, true]);
  });
});

describe("daySegments", () => {
  it("shows bookings, the free time around their buffers and breaks", () => {
    const cal = calendar({
      items: [booking("bkg_1", "10:00", "10:30", { staff_blocked: during("09:50", "10:40") })],
      working: [
        { staff_id: "stf_1", during: during("09:00", "12:00") },
        { staff_id: "stf_1", during: during("13:00", "15:00") },
        { staff_id: "stf_2", during: during("06:00", "22:00") },
      ],
    });
    expect(show(cal)).toEqual([
      "09:00-09:50 free",
      "10:00-10:30 bkg_1",
      "10:40-12:00 free",
      "12:00-13:00 Unavailable",
      "13:00-15:00 free",
    ]);
  });

  it("offers only time still to come, on five minute steps", () => {
    expect(show(calendar(), "10:02")).toEqual(["10:05-12:00 free"]);
    expect(show(calendar(), "11:58")).toEqual([]);
  });

  it("names time off, for one person or the whole business", () => {
    const off = (staff_id: string | null) => ({ id: "tof_1", staff_id, kind: "leave" as const, holiday_id: null, reason: null, during: during("10:00", "11:00") });
    const working = [
      { staff_id: "stf_1", during: during("09:00", "10:00") },
      { staff_id: "stf_1", during: during("11:00", "12:00") },
    ];
    const want = ["09:00-10:00 free", "10:00-11:00 Time off", "11:00-12:00 free"];
    expect(show(calendar({ working, time_off: [off("stf_1")] }))).toEqual(want);
    expect(show(calendar({ working, time_off: [off(null)] }))).toEqual(want);
    expect(dayOffLabel(calendar({ working: [], time_off: [off("stf_1")] }), "stf_1", DAY)).toBe("Time off");
    expect(dayOffLabel(calendar({ working: [], time_off: [off("stf_2")] }), "stf_1", DAY)).toBe("Not working");
    expect(dayOffLabel(calendar(), "stf_1", DAY)).toBeNull();
  });

  it("shows a night booking on both of its dates", () => {
    const night = booking("bkg_n", "23:30", "23:45");
    night.appointment.end = t("00:30", "2026-06-03");
    const cal = calendar({ items: [night] });
    expect(bookingsOn(cal, DAY)).toHaveLength(1);
    expect(bookingsOn(cal, "2026-06-03")).toHaveLength(1);
    expect(bookingsOn(cal, "2026-06-04")).toHaveLength(0);
  });
});

it("lists only the flags that are set", () => {
  expect(bookingFlags(booking("b", "09:00", "10:00"))).toEqual([]);
  expect(bookingFlags(booking("b", "09:00", "10:00", { payment_status: "awaiting", override_reason: "Wedding", open_report: true }))).toEqual([
    "Deposit awaiting",
    "Report open",
    "After hours",
  ]);
});

describe("the day grid", () => {
  const hours = (cal: Calendar) => {
    const { start, end } = gridHours(cal, DAY);
    return `${localTime(start, ZONE)}-${localTime(end, ZONE)}`;
  };

  it("covers working time and bookings in whole hours", () => {
    expect(hours(calendar({ working: [{ staff_id: "stf_1", during: during("08:30", "17:15") }] }))).toBe("08:00-18:00");
    expect(hours(calendar({ items: [booking("late", "18:40", "19:20")] }))).toBe("09:00-20:00");
    expect(hours(calendar({ working: [] }))).toBe("09:00-17:00");
  });

  it("puts overlapping bookings side by side and the rest at full width", () => {
    const cal = calendar({
      items: [booking("a", "09:00", "10:00", { status: "cancelled" }), booking("b", "09:30", "10:30"), booking("c", "11:00", "11:30")],
      working: [],
    });
    const lanes = placeSegments(daySegments(cal, "stf_1", DAY, Date.parse(t("12:00")))).map((p) => `${p.lane}/${p.lanes}`);
    expect(lanes).toEqual(["0/2", "1/2", "0/1"]);
  });

  it("does not split back-to-back bookings", () => {
    const cal = calendar({ items: [booking("a", "09:00", "10:00"), booking("b", "10:00", "11:00")], working: [] });
    expect(placeSegments(daySegments(cal, "stf_1", DAY, 0)).map((p) => p.lanes)).toEqual([1, 1]);
  });
});
