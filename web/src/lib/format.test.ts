import { describe, expect, it } from "vitest";

import { formatDate, formatDateTime, formatMoney, formatTime, formatTimeRange, zoneAbbreviation } from "./format";

// S03-AC2: "9:00 AM EAT" times, weekday dates, "ETB 350" and "ETB 350.50".
describe("formatTime", () => {
  it.each([
    ["2026-09-15T06:00:00Z", "Africa/Addis_Ababa", "9:00 AM EAT"],
    ["2026-09-15T21:00:00Z", "Africa/Addis_Ababa", "12:00 AM EAT"],
    ["2026-09-15T09:00:00Z", "Africa/Addis_Ababa", "12:00 PM EAT"],
    ["2026-09-15T09:45:00Z", "Africa/Addis_Ababa", "12:45 PM EAT"],
    ["2026-09-15T20:59:00Z", "Africa/Addis_Ababa", "11:59 PM EAT"],
    ["2026-09-15T06:00:00Z", "UTC", "6:00 AM UTC"],
  ])("%s in %s is %s", (iso, zone, expected) => {
    expect(formatTime(iso, zone)).toBe(expected);
  });

  it("uses the zone's own abbreviation across a DST change", () => {
    expect(formatTime("2026-03-07T15:00:00Z", "America/New_York")).toBe("10:00 AM EST");
    expect(formatTime("2026-03-09T14:00:00Z", "America/New_York")).toBe("10:00 AM EDT");
  });

  it("defaults to the Ethiopian zone", () => {
    expect(formatTime(new Date("2026-09-15T06:30:00Z"))).toBe("9:30 AM EAT");
  });

  it("rejects an invalid date", () => {
    expect(() => formatTime("not a date")).toThrow(RangeError);
  });
});

describe("formatTimeRange", () => {
  it("shows the zone once", () => {
    expect(formatTimeRange("2026-09-15T06:00:00Z", "2026-09-15T06:45:00Z")).toBe("9:00 AM to 9:45 AM EAT");
  });
});

describe("formatDate", () => {
  it("shows the weekday in both styles", () => {
    expect(formatDate("2026-09-15T06:00:00Z")).toBe("Tuesday, 15 September 2026");
    expect(formatDate("2026-09-15T06:00:00Z", "Africa/Addis_Ababa", "short")).toBe("Tue, 15 Sep");
  });

  it("uses the provider's calendar day, not UTC's", () => {
    // 22:30 UTC on Monday is already Tuesday in Addis Ababa.
    expect(formatDate("2026-09-14T22:30:00Z", "Africa/Addis_Ababa", "short")).toBe("Tue, 15 Sep");
    expect(formatDate("2026-09-14T22:30:00Z", "UTC", "short")).toBe("Mon, 14 Sep");
  });

  it("combines date and time", () => {
    expect(formatDateTime("2026-09-15T06:00:00Z")).toBe("Tue, 15 Sep at 9:00 AM EAT");
  });
});

describe("zoneAbbreviation", () => {
  it("names East Africa EAT rather than GMT+3", () => {
    expect(zoneAbbreviation("Africa/Addis_Ababa")).toBe("EAT");
  });
});

describe("formatMoney", () => {
  it.each([
    [35_000, "ETB 350"],
    [35_050, "ETB 350.50"],
    [35_005, "ETB 350.05"],
    [0, "ETB 0"],
    [5, "ETB 0.05"],
    [125_000, "ETB 1,250"],
    [123_456_789, "ETB 1,234,567.89"],
    [-5_000, "-ETB 50"],
  ])("%i santim is %s", (minor, expected) => {
    expect(formatMoney(minor)).toBe(expected);
  });

  it("refuses fractional minor units", () => {
    expect(() => formatMoney(350.5)).toThrow(RangeError);
  });
});
