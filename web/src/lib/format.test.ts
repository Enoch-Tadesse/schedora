import { describe, expect, it } from "vitest";

import { formatDate, formatDateTime, formatMoney, formatTime, formatTimeRange, zoneAbbreviation } from "./format";

// S03-AC2: "9:00 AM EST" times, weekday dates, "$350" and "$350.50".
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

  it("defaults to New York", () => {
    expect(formatTime(new Date("2026-09-15T13:30:00Z"))).toBe("9:30 AM EDT");
  });

  it("rejects an invalid date", () => {
    expect(() => formatTime("not a date")).toThrow(RangeError);
  });
});

describe("formatTimeRange", () => {
  it("shows the zone once", () => {
    expect(formatTimeRange("2026-09-15T13:00:00Z", "2026-09-15T13:45:00Z")).toBe("9:00 AM to 9:45 AM EDT");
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
    expect(formatDateTime("2026-09-15T13:00:00Z")).toBe("Tue, 15 Sep at 9:00 AM EDT");
  });
});

describe("zoneAbbreviation", () => {
  it("names East Africa EAT rather than GMT+3", () => {
    expect(zoneAbbreviation("Africa/Addis_Ababa")).toBe("EAT");
  });
});

describe("formatMoney", () => {
  it.each([
    [35_000, "$350"],
    [35_050, "$350.50"],
    [35_005, "$350.05"],
    [0, "$0"],
    [5, "$0.05"],
    [125_000, "$1,250"],
    [123_456_789, "$1,234,567.89"],
    [-5_000, "-$50"],
  ])("%i cents is %s", (minor, expected) => {
    expect(formatMoney(minor)).toBe(expected);
  });

  it("names a currency that has no symbol here", () => {
    expect(formatMoney(35_000, "ETB")).toBe("ETB 350");
  });

  it("refuses fractional minor units", () => {
    expect(() => formatMoney(350.5)).toThrow(RangeError);
  });
});
