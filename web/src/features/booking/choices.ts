// The booking flow keeps every choice in its address (UFS §6.3), so refresh,
// Back and the return from sign-in restore them.

import type { ProviderPage, ServiceSummary } from "../../lib/bookingApi";
import { pickServices, staffForAll } from "../../lib/visit";

export type Step = "service" | "time" | "review";

export interface Choices {
  step: Step;
  /** In the order they were chosen. */
  serviceIds: string[];
  optionIds: string[];
  /** Empty: any available staff. */
  staffId: string;
  /** ISO instant in UTC, or empty. */
  start: string;
  /** Empty: the customer themselves. */
  attendeeId: string;
}

const list = (value: string | null) => [...new Set((value ?? "").split(",").filter(Boolean))];

export function parseChoices(params: URLSearchParams): Choices {
  const step = params.get("step");
  const start = params.get("start") ?? "";
  return {
    step: step === "time" || step === "review" ? step : "service",
    serviceIds: list(params.get("service")),
    optionIds: list(params.get("options")).sort(),
    staffId: params.get("staff") ?? "",
    start: Number.isNaN(Date.parse(start)) ? "" : start,
    attendeeId: params.get("attendee") ?? "",
  };
}

export function flowPath(slug: string, choices: Partial<Choices>): string {
  const params = new URLSearchParams({ step: choices.step ?? "service" });
  const add = (name: string, value: string | undefined) => {
    if (value) {
      params.set(name, value);
    }
  };
  add("service", choices.serviceIds?.join(","));
  add("options", choices.optionIds?.join(","));
  add("staff", choices.staffId);
  add("start", choices.start);
  add("attendee", choices.attendeeId);
  return `/p/${encodeURIComponent(slug)}/book?${params.toString()}`;
}

/** The first step that still needs an answer, so a cut-off address never shows a broken step. */
export function reachableStep(choices: Choices, service: ServiceSummary | undefined): Step {
  if (!service) {
    return "service";
  }
  if (choices.step === "review" && !choices.start) {
    return "time";
  }
  return choices.step;
}

/** Everything chosen for one visit, seen as one service. */
export interface Visit extends ServiceSummary {
  parts: ServiceSummary[];
}

export function visitOf(page: Pick<ProviderPage, "services">, serviceIds: string[]): Visit | undefined {
  const parts = pickServices(page.services, serviceIds);
  const [first] = parts;
  if (!first) {
    return undefined;
  }
  return {
    ...first,
    name: parts.map((s) => s.name).join(" + "),
    duration_minutes: parts.reduce((sum, s) => sum + s.duration_minutes, 0),
    price: { ...first.price, amount_minor: parts.reduce((sum, s) => sum + s.price.amount_minor, 0) },
    options: parts.flatMap((s) => s.options),
    eligible_staff_ids: staffForAll(parts, parts.map((s) => s.id)),
    parts,
  };
}

export interface Totals {
  minutes: number;
  amountMinor: number;
}

export function totals(service: ServiceSummary, optionIds: string[]): Totals {
  return service.options
    .filter((o) => optionIds.includes(o.id))
    .reduce(
      (sum, o) => ({
        minutes: sum.minutes + o.extra_minutes,
        amountMinor: sum.amountMinor + o.extra_price.amount_minor,
      }),
      { minutes: service.duration_minutes, amountMinor: service.price.amount_minor },
    );
}

export const RANGE_DAYS = 14;

/** The provider-local calendar date of an instant, YYYY-MM-DD. */
export function localDate(at: Date, zone: string): string {
  return new Intl.DateTimeFormat("en-CA", { timeZone: zone, year: "numeric", month: "2-digit", day: "2-digit" }).format(at);
}

export function addDays(date: string, days: number): string {
  const d = new Date(`${date}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + days);
  return d.toISOString().slice(0, 10);
}

/** First day of the 14 day range that holds the chosen time, counted from today. */
export function rangeStart(today: string, chosen: string | null): string {
  if (!chosen || chosen <= today) {
    return today;
  }
  const days = Math.round((Date.parse(chosen) - Date.parse(today)) / 86_400_000);
  return addDays(today, Math.floor(days / RANGE_DAYS) * RANGE_DAYS);
}
