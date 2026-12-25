import { expect, it } from "vitest";

import type { Booking } from "./bookingApi";
import { calendarFile, googleCalendarHref } from "./calendarFile";

const booking = (sensitive = false) =>
  ({
    id: "bkg_1", version: 3,
    provider: { name: "Selam Salon; Bole" },
    service: { name: "Haircut, wash", sensitive },
    staff: { display_name: "Hana" },
    appointment: { start: "2026-06-02T07:00:00Z", end: "2026-06-02T07:45:00Z" },
    time_zone: "Africa/Addis_Ababa",
    location: { landmark: "Next to the post office", sub_city: "Bole" },
    arrival_notes: "Second floor.\nRing the bell and wait for somebody to open the green door on your left, please.",
  }) as unknown as Booking;

it("writes one event in UTC with a two hour alarm", () => {
  const text = calendarFile(booking(), new Date("2026-06-01T12:00:00Z"));
  const unfolded = text.replaceAll("\r\n ", "").split("\r\n");
  expect(unfolded).toEqual(
    expect.arrayContaining([
      "UID:bkg_1@schedora", "SEQUENCE:3", "DTSTAMP:20260601T120000Z", "DTSTART:20260602T070000Z", "DTEND:20260602T074500Z",
      "SUMMARY:Haircut\\, wash\\, Selam Salon\\; Bole", "LOCATION:Next to the post office\\, Bole", "TRIGGER:-PT2H",
      "DESCRIPTION:With Hana\\nSecond floor.\\nRing the bell and wait for somebody to open the green door on your left\\, please.",
    ]),
  );
  for (const line of text.split("\r\n")) {
    expect(new TextEncoder().encode(line).length).toBeLessThanOrEqual(75);
  }
});

it("names nothing about a sensitive service", () => {
  for (const text of [calendarFile(booking(true)), decodeURIComponent(googleCalendarHref(booking(true)))]) {
    expect(text).toContain("Private");
    expect(text).not.toMatch(/Haircut|Selam|Hana|Bole|post office|Second floor/);
  }
});

it("prepares a Google Calendar entry in the business's zone", () => {
  const url = new URL(googleCalendarHref(booking()));
  expect(url.origin + url.pathname).toBe("https://calendar.google.com/calendar/render");
  expect(Object.fromEntries(url.searchParams)).toMatchObject({
    action: "TEMPLATE", text: "Haircut, wash, Selam Salon; Bole", dates: "20260602T070000Z/20260602T074500Z",
    ctz: "Africa/Addis_Ababa", location: "Next to the post office, Bole",
  });
});
