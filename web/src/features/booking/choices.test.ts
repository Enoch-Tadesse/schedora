import { describe, expect, it } from "vitest";

import type { ServiceSummary } from "../../lib/bookingApi";
import { addDays, flowPath, localDate, parseChoices, rangeStart, reachableStep, totals } from "./choices";

const money = (amount_minor: number) => ({ amount_minor, currency: "ETB" });
const service: ServiceSummary = {
  id: "svc_1",
  name: "Haircut",
  description: null,
  duration_minutes: 45,
  price: money(50000),
  deposit: { type: "none", value: 0 },
  policy_version_id: "pol_1",
  options: [
    { id: "opt_1", name: "Wash", extra_minutes: 15, extra_price: money(10000) },
    { id: "opt_2", name: "Beard", extra_minutes: 10, extra_price: money(5000) },
  ],
  eligible_staff_ids: ["stf_1"],
};

describe("booking choices in the address", () => {
  it("survives a round trip", () => {
    const choices = {
      step: "review" as const,
      serviceIds: ["svc_1", "svc_2"],
      optionIds: ["opt_1", "opt_2"],
      staffId: "stf_1",
      start: "2026-06-02T07:00:00Z",
      attendeeId: "att_1",
    };
    const path = flowPath("bole-hair", choices);
    expect(path.startsWith("/p/bole-hair/book?step=review")).toBe(true);
    expect(parseChoices(new URLSearchParams(path.split("?")[1]))).toEqual(choices);
  });

  it("ignores broken values", () => {
    expect(parseChoices(new URLSearchParams("step=pay&options=,b,a,b,&start=soon"))).toEqual({
      step: "service",
      serviceIds: [],
      optionIds: ["a", "b"],
      staffId: "",
      start: "",
      attendeeId: "",
    });
  });

  it("never opens a step whose earlier answers are missing", () => {
    const at = (query: string) => parseChoices(new URLSearchParams(query));
    expect(reachableStep(at("step=review&start=2026-06-02T07:00:00Z"), undefined)).toBe("service");
    expect(reachableStep(at("step=review&service=svc_1"), service)).toBe("time");
    expect(reachableStep(at("step=review&service=svc_1&start=2026-06-02T07:00:00Z"), service)).toBe("review");
  });

  it("adds options to the duration and price", () => {
    expect(totals(service, [])).toEqual({ minutes: 45, amountMinor: 50000 });
    expect(totals(service, ["opt_1", "opt_2"])).toEqual({ minutes: 70, amountMinor: 65000 });
  });

  it("uses the business's calendar date, not the device's", () => {
    expect(localDate(new Date("2026-06-01T21:30:00Z"), "Africa/Addis_Ababa")).toBe("2026-06-02");
    expect(localDate(new Date("2026-06-01T20:59:00Z"), "Africa/Addis_Ababa")).toBe("2026-06-01");
  });

  it("opens the 14 day range that holds the chosen day", () => {
    expect(addDays("2026-02-27", 2)).toBe("2026-03-01");
    expect(rangeStart("2026-06-01", null)).toBe("2026-06-01");
    expect(rangeStart("2026-06-01", "2026-05-30")).toBe("2026-06-01");
    expect(rangeStart("2026-06-01", "2026-06-14")).toBe("2026-06-01");
    expect(rangeStart("2026-06-01", "2026-06-15")).toBe("2026-06-15");
  });
});
