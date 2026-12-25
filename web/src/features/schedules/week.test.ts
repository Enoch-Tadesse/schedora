import { describe, expect, it } from "vitest";

import { messages } from "../../lib/messages";
import type { Schedule } from "../../lib/scheduleApi";
import { spanText } from "./text";
import { localSpan, startValues } from "./timeOff";
import { breakProblems, overnight, patterns, weekProblems } from "./week";

const day = (weekday: number, start: string, end: string) => ({ weekday, start, end });

describe("weekProblems", () => {
  it("accepts back-to-back and overnight hours", () => {
    expect(weekProblems([day(0, "09:00", "12:00"), day(0, "12:00", "17:00"), day(1, "20:00", "02:00"), day(2, "02:00", "06:00")])).toEqual({});
    expect(overnight({ start: "20:00", end: "02:00" })).toBe(true);
    expect(overnight({ start: "20:00", end: "" })).toBe(false);
  });

  it("finds overlaps on the day, the next day and across the week's end", () => {
    expect(weekProblems([day(0, "09:00", "12:00"), day(0, "11:59", "13:00")])).toEqual({ 1: messages.hoursOverlap });
    expect(weekProblems([day(1, "20:00", "02:00"), day(2, "01:00", "06:00")])).toEqual({ 1: messages.hoursOverlap });
    expect(weekProblems([day(6, "20:00", "02:00"), day(0, "01:00", "06:00")])).toEqual({ 1: messages.hoursOverlap });
  });

  it("asks for both times and refuses an empty interval", () => {
    expect(weekProblems([day(0, "", "12:00"), day(1, "09:00", "09:00")])).toEqual({ 0: messages.enterTimes, 1: messages.timesDiffer });
  });
});

describe("breakProblems", () => {
  it("keeps breaks inside the interval, also after midnight", () => {
    expect(breakProblems({ start: "09:00", end: "17:00" }, [day(0, "09:00", "09:30"), day(0, "16:30", "17:00")])).toEqual({});
    expect(breakProblems({ start: "20:00", end: "04:00" }, [day(0, "23:30", "00:30"), day(0, "03:30", "04:00")])).toEqual({});
    expect(breakProblems({ start: "09:00", end: "17:00" }, [day(0, "08:30", "09:30")])).toEqual({ 0: messages.breakOutside });
    expect(breakProblems({ start: "20:00", end: "04:00" }, [day(0, "03:30", "04:30")])).toEqual({ 0: messages.breakOutside });
    expect(breakProblems({ start: "09:00", end: "17:00" }, [day(0, "13:00", "12:00")])).toEqual({ 0: messages.breakOutside });
  });

  it("finds breaks that overlap", () => {
    expect(breakProblems({ start: "09:00", end: "17:00" }, [day(0, "12:00", "13:00"), day(0, "12:30", "13:30")])).toEqual({ 1: messages.breaksOverlap });
  });
});

describe("patterns", () => {
  const rule = (id: string, from: string, to: string | null, start: string) => ({
    id,
    weekday: 0,
    start_local: start,
    end_local: "17:00",
    effective_from: from,
    effective_to: to,
  });

  it("splits the schedule where the weekly hours change", () => {
    const schedule = {
      time_zone: "Africa/Addis_Ababa",
      from_date: "2026-06-01",
      to_date: "2026-08-31",
      rules: [rule("a", "2026-01-01", "2026-06-30", "09:00"), rule("b", "2026-07-01", null, "10:00")],
      breaks: [{ id: "x", rule_id: "a", start_local: "12:00", end_local: "13:00" }],
      time_off: [],
    } as unknown as Schedule;
    const weeks = patterns(schedule);
    expect(weeks.map((w) => [w.from, w.rules.map((r) => r.id), w.rules.flatMap((r) => r.breaks).length])).toEqual([
      ["2026-06-01", ["a"], 1],
      ["2026-07-01", ["b"], 0],
    ]);
  });
});

describe("time off", () => {
  const zone = "Africa/Addis_Ababa";
  // 14:30 in Addis Ababa.
  const now = Date.parse("2026-06-01T11:30:00Z");

  it("runs an absence from now to the end of the local day", () => {
    expect(localSpan(startValues("stf_1", true, true, zone, now))).toEqual({ start: "2026-06-01T14:30", end: "2026-06-02T00:00" });
  });

  it("counts the last day in full", () => {
    const values = { ...startValues("stf_1", false, true, zone, now), endDate: "2026-06-03" };
    expect(localSpan(values)).toEqual({ start: "2026-06-01T00:00", end: "2026-06-04T00:00" });
  });

  it("reads as days or as times", () => {
    expect(spanText({ start: "2026-05-31T21:00:00Z", end: "2026-06-01T21:00:00Z" }, zone)).toBe("Mon, 1 Jun");
    expect(spanText({ start: "2026-05-31T21:00:00Z", end: "2026-06-03T21:00:00Z" }, zone)).toBe("Mon, 1 Jun to Wed, 3 Jun");
    expect(spanText({ start: "2026-06-01T06:00:00Z", end: "2026-06-01T08:00:00Z" }, zone)).toContain("Mon, 1 Jun, 9:00");
  });
});
