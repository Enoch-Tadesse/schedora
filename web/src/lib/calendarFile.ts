// Add to calendar (AC-029): a file for the device's calendar and a Google
// Calendar link, both made in the browser.

import type { Booking } from "./bookingApi";
import { messages } from "./messages";

const utc = (iso: string) => new Date(iso).toISOString().replace(/[-:]|\.\d{3}/g, "");

const escape = (text: string) => text.replace(/[\\;,]/g, (c) => `\\${c}`).replace(/\r?\n/g, "\\n");

/** Lines longer than 75 bytes continue on the next line, after a space (RFC 5545). */
function fold(line: string): string {
  const encoder = new TextEncoder();
  const out: string[] = [];
  let part = "";
  let size = 0;
  for (const char of line) {
    const n = encoder.encode(char).length;
    if (size + n > (out.length === 0 ? 75 : 74)) {
      out.push(part);
      part = "";
      size = 0;
    }
    part += char;
    size += n;
  }
  return [...out, part].join("\r\n ");
}

/** What a calendar may know. Calendars are shared and synced, so sensitive services stay unnamed. */
function entry(b: Booking) {
  if (b.service.sensitive) {
    return { title: messages.privateAppointment, place: "", notes: "" };
  }
  return {
    title: `${b.service.name}, ${b.provider.name}`,
    place: [b.location.landmark, b.location.sub_city].join(", "),
    notes: [`${messages.withStaff} ${b.staff.display_name}`, b.arrival_notes].filter(Boolean).join("\n"),
  };
}

export function calendarFile(b: Booking, now = new Date()): string {
  const e = entry(b);
  const lines = [
    "BEGIN:VCALENDAR",
    "VERSION:2.0",
    "PRODID:-//Schedora//Bookings//EN",
    "METHOD:PUBLISH",
    "BEGIN:VEVENT",
    `UID:${b.id}@schedora`,
    // A file downloaded after a change replaces the older entry.
    `SEQUENCE:${b.version}`,
    `DTSTAMP:${utc(now.toISOString())}`,
    `DTSTART:${utc(b.appointment.start)}`,
    `DTEND:${utc(b.appointment.end)}`,
    `SUMMARY:${escape(e.title)}`,
    ...(e.place ? [`LOCATION:${escape(e.place)}`] : []),
    ...(e.notes ? [`DESCRIPTION:${escape(e.notes)}`] : []),
    "BEGIN:VALARM",
    "ACTION:DISPLAY",
    `DESCRIPTION:${escape(e.title)}`,
    "TRIGGER:-PT2H",
    "END:VALARM",
    "END:VEVENT",
    "END:VCALENDAR",
  ];
  return lines.map(fold).join("\r\n") + "\r\n";
}

export function googleCalendarHref(b: Booking): string {
  const e = entry(b);
  const params = new URLSearchParams({
    action: "TEMPLATE",
    text: e.title,
    dates: `${utc(b.appointment.start)}/${utc(b.appointment.end)}`,
    ctz: b.time_zone,
  });
  if (e.place) {
    params.set("location", e.place);
  }
  if (e.notes) {
    params.set("details", e.notes);
  }
  return `https://calendar.google.com/calendar/render?${params.toString()}`;
}

export function downloadCalendarFile(b: Booking): void {
  const url = URL.createObjectURL(new Blob([calendarFile(b)], { type: "text/calendar;charset=utf-8" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = "appointment.ics";
  link.click();
  // Safari still reads the address after the click.
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}
