// What the calendar shows, worked out from the API's bookings and working time.

import type { Calendar, CalendarBooking } from "../../lib/bookingApi";
import { messages } from "../../lib/messages";
import { formatDate } from "../../lib/format";
import { addDays } from "../booking/choices";

export type CalendarMode = "day" | "week";

export interface Span {
  start: number;
  end: number;
}

export type Segment =
  | (Span & { kind: "booking"; booking: CalendarBooking })
  | (Span & { kind: "free" })
  | (Span & { kind: "closed"; label: string });

/** The clock time of an instant in a zone, HH:MM. */
export function localTime(at: number, zone: string): string {
  return new Intl.DateTimeFormat("en-GB", { timeZone: zone, hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(at);
}

/** The instant of a local date and HH:MM in a zone. */
export function zonedInstant(date: string, time: string, zone: string): number {
  const wall = Date.parse(`${date}T${time}:00Z`);
  let at = wall;
  // The second pass settles times next to a clock change.
  for (let i = 0; i < 2; i++) {
    const shown = new Intl.DateTimeFormat("en-CA", { timeZone: zone, year: "numeric", month: "2-digit", day: "2-digit" }).format(at);
    at += wall - Date.parse(`${shown}T${localTime(at, zone)}:00Z`);
  }
  return at;
}

export function isDate(value: string | null): value is string {
  return value !== null && /^\d{4}-\d{2}-\d{2}$/.test(value) && !Number.isNaN(Date.parse(value));
}

/** Monday of the week that holds the date. */
export function weekStart(date: string): string {
  const weekday = (new Date(`${date}T00:00:00Z`).getUTCDay() + 6) % 7;
  return addDays(date, -weekday);
}

export function calendarDates(date: string, mode: CalendarMode): string[] {
  const first = mode === "week" ? weekStart(date) : date;
  return Array.from({ length: mode === "week" ? 7 : 1 }, (_, i) => addDays(first, i));
}

const toSpan = (r: { start: string; end: string }): Span => ({ start: Date.parse(r.start), end: Date.parse(r.end) });

function subtract(from: Span[], cuts: Span[]): Span[] {
  return cuts.reduce(
    (left, cut) =>
      left.flatMap((s) =>
        cut.end <= s.start || cut.start >= s.end
          ? [s]
          : [
              { start: s.start, end: cut.start },
              { start: cut.end, end: s.end },
            ].filter((part) => part.start < part.end),
      ),
    from,
  );
}

const byStart = (a: Span, b: Span) => a.start - b.start || a.end - b.end;

/** The spans that touch the local date, cut at its midnights. */
function onDate(spans: Span[], date: string, zone: string): Span[] {
  const day = { start: zonedInstant(date, "00:00", zone), end: zonedInstant(addDays(date, 1), "00:00", zone) };
  return spans
    .filter((s) => s.start < day.end && s.end > day.start)
    .map((s) => ({ start: Math.max(s.start, day.start), end: Math.min(s.end, day.end) }));
}

export function bookingsOn(cal: Calendar, date: string, staffId?: string): CalendarBooking[] {
  return cal.items.filter(
    (b) => (!staffId || b.staff_id === staffId) && onDate([toSpan(b.appointment)], date, cal.time_zone).length > 0,
  );
}

const MINUTE = 60_000;
const SLOT = 5 * MINUTE;

/** One staff member's day in order: bookings, free time still to come and unavailable time. */
export function daySegments(cal: Calendar, staffId: string, date: string, now: number): Segment[] {
  const zone = cal.time_zone;
  const bookings = bookingsOn(cal, date, staffId);
  const segments: Segment[] = bookings.map((booking) => ({ kind: "booking", booking, ...toSpan(booking.appointment) }));
  const working = onDate(cal.working.filter((w) => w.staff_id === staffId).map((w) => toSpan(w.during)), date, zone).sort(byStart);
  const off = onDate(
    cal.time_off.filter((t) => t.staff_id === null || t.staff_id === staffId).map((t) => toSpan(t.during)),
    date,
    zone,
  );
  const first = working[0];
  const last = working[working.length - 1];
  if (first && last) {
    const held = bookings.filter((b) => b.status === "pending" || b.status === "confirmed").map((b) => toSpan(b.staff_blocked));
    for (const s of subtract(working, held)) {
      const start = Math.max(s.start, Math.ceil(now / SLOT) * SLOT);
      if (s.end - start >= SLOT) {
        segments.push({ kind: "free", start, end: s.end });
      }
    }
    for (const s of off) {
      segments.push({ kind: "closed", label: messages.timeOff, ...s });
    }
    const gaps = subtract([{ start: first.start, end: last.end }], [...working, ...off]);
    for (const s of gaps) {
      segments.push({ kind: "closed", label: messages.unavailable, ...s });
    }
  }
  return segments.sort(byStart);
}

/** Why a staff member has no working time on the date, or null when they work. */
export function dayOffLabel(cal: Calendar, staffId: string, date: string): string | null {
  const touches = (spans: Array<{ start: string; end: string }>) => onDate(spans.map(toSpan), date, cal.time_zone).length > 0;
  if (touches(cal.working.filter((w) => w.staff_id === staffId).map((w) => w.during))) {
    return null;
  }
  return touches(cal.time_off.filter((t) => t.staff_id === null || t.staff_id === staffId).map((t) => t.during))
    ? messages.timeOff
    : messages.notWorking;
}

export function bookingFlags(b: CalendarBooking): string[] {
  const flags: Array<[boolean, string]> = [
    [b.payment_status === "awaiting", messages.flagDeposit],
    [b.open_report, messages.flagReport],
    [b.reminder_undelivered, messages.flagUndelivered],
    [b.customer_unreachable, messages.flagUnreachable],
    [b.override_reason !== null, messages.flagAfterHours],
  ];
  return flags.filter(([on]) => on).map(([, label]) => label);
}

/** Noon UTC falls on the same calendar day in every zone the product serves. */
export const dayTitle = (date: string, style: "long" | "short") => formatDate(`${date}T12:00:00Z`, "UTC", style);

export function calendarHeading(mode: CalendarMode, dates: string[]): string {
  const [from = "", to = from] = [dates[0], dates[dates.length - 1]];
  return mode === "week" ? `${dayTitle(from, "short")} to ${dayTitle(to, "short")}` : dayTitle(from, "long");
}

const HOUR = 60 * MINUTE;

/** The whole hours the day grid covers: everyone's working time and bookings, 9 to 17 when there is neither. */
export function gridHours(cal: Calendar, date: string): Span {
  const zone = cal.time_zone;
  const midnight = zonedInstant(date, "00:00", zone);
  const spans = onDate([...cal.working.map((w) => toSpan(w.during)), ...cal.items.map((b) => toSpan(b.appointment))], date, zone);
  if (spans.length === 0) {
    return { start: midnight + 9 * HOUR, end: midnight + 17 * HOUR };
  }
  // Counted from midnight, so that zones with half hours keep whole hours.
  const start = Math.floor((Math.min(...spans.map((s) => s.start)) - midnight) / HOUR);
  const end = Math.ceil((Math.max(...spans.map((s) => s.end)) - midnight) / HOUR);
  return { start: midnight + start * HOUR, end: midnight + end * HOUR };
}

export interface Placed {
  segment: Segment;
  lane: number;
  lanes: number;
}

/** Segments that overlap, such as a cancelled booking and the time it freed, sit side by side. */
export function placeSegments(segments: Segment[]): Placed[] {
  const placed: Placed[] = [];
  let group: Placed[] = [];
  let ends: number[] = [];
  const close = () => {
    group.forEach((p) => (p.lanes = ends.length));
    group = [];
    ends = [];
  };
  for (const segment of segments) {
    if (ends.length > 0 && ends.every((end) => end <= segment.start)) {
      close();
    }
    const free = ends.findIndex((end) => end <= segment.start);
    const lane = free === -1 ? ends.length : free;
    ends[lane] = segment.end;
    const next = { segment, lane, lanes: 1 };
    group.push(next);
    placed.push(next);
  }
  close();
  return placed;
}
