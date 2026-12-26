// Time, date and money formatting (UFS §2.5, NFR-031, TSP Appendix C).
// Every time carries AM or PM and the provider's zone abbreviation; every
// date carries the weekday; money shows cents only when there are any.

export const DEFAULT_ZONE = "America/New_York";

// Intl names American zones ("EST"), but gives "GMT+3" for East Africa,
// where people read "EAT".
const ZONE_ABBREVIATIONS: Record<string, string> = {
  "Africa/Addis_Ababa": "EAT",
  "Africa/Nairobi": "EAT",
  "Africa/Asmara": "EAT",
  "Africa/Djibouti": "EAT",
  "Africa/Mogadishu": "EAT",
  "Africa/Kampala": "EAT",
  "Africa/Dar_es_Salaam": "EAT",
  UTC: "UTC",
  "Etc/UTC": "UTC",
};

type DateInput = Date | string | number;

function toDate(value: DateInput): Date {
  const date = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(date.getTime())) {
    throw new RangeError(`Invalid date: ${String(value)}`);
  }
  return date;
}

function parts(date: Date, zone: string, options: Intl.DateTimeFormatOptions): Record<string, string> {
  const out: Record<string, string> = {};
  for (const part of new Intl.DateTimeFormat("en-US", { ...options, timeZone: zone }).formatToParts(date)) {
    out[part.type] = part.value;
  }
  return out;
}

export function zoneAbbreviation(zone: string, at: DateInput = new Date()): string {
  const known = ZONE_ABBREVIATIONS[zone];
  if (known) {
    return known;
  }
  return parts(toDate(at), zone, { timeZoneName: "short" })["timeZoneName"] ?? zone;
}

/** "9:00 AM EST" */
export function formatTime(value: DateInput, zone: string = DEFAULT_ZONE): string {
  const date = toDate(value);
  const p = parts(date, zone, { hour: "numeric", minute: "2-digit", hour12: true });
  return `${p["hour"]}:${p["minute"]} ${(p["dayPeriod"] ?? "").toUpperCase()} ${zoneAbbreviation(zone, date)}`;
}

/** "9:00 AM to 9:45 AM EST" */
export function formatTimeRange(start: DateInput, end: DateInput, zone: string = DEFAULT_ZONE): string {
  const from = formatTime(start, zone);
  const to = formatTime(end, zone);
  const abbreviation = ` ${zoneAbbreviation(zone, toDate(start))}`;
  return `${from.endsWith(abbreviation) ? from.slice(0, -abbreviation.length) : from} to ${to}`;
}

export type DateStyle = "long" | "short";

/** long: "Tuesday, 15 September 2026"; short: "Tue, 15 Sep" */
export function formatDate(value: DateInput, zone: string = DEFAULT_ZONE, style: DateStyle = "long"): string {
  const date = toDate(value);
  if (style === "short") {
    const p = parts(date, zone, { weekday: "short", day: "numeric", month: "short" });
    return `${p["weekday"]}, ${p["day"]} ${p["month"]}`;
  }
  const p = parts(date, zone, { weekday: "long", day: "numeric", month: "long", year: "numeric" });
  return `${p["weekday"]}, ${p["day"]} ${p["month"]} ${p["year"]}`;
}

/** "Tue, 15 Sep at 9:00 AM EAT" */
export function formatDateTime(value: DateInput, zone: string = DEFAULT_ZONE): string {
  return `${formatDate(value, zone, "short")} at ${formatTime(value, zone)}`;
}

const MINOR_UNITS: Record<string, number> = { USD: 2 };
const SYMBOLS: Record<string, string> = { USD: "$" };

/** "$35", "$35.50", "$1,250", or "EUR 35" without a known symbol, from integer minor units (cents). */
export function formatMoney(minor: number, currency = "USD"): string {
  if (!Number.isSafeInteger(minor)) {
    throw new RangeError(`Money must be an integer number of minor units, got ${minor}`);
  }
  const digits = MINOR_UNITS[currency] ?? 2;
  const factor = 10 ** digits;
  const negative = minor < 0;
  const absolute = Math.abs(minor);
  const whole = Math.trunc(absolute / factor);
  const fraction = absolute % factor;
  const wholeText = whole.toLocaleString("en-US");
  const amount = fraction === 0 ? wholeText : `${wholeText}.${String(fraction).padStart(digits, "0")}`;
  return `${negative ? "-" : ""}${SYMBOLS[currency] ?? `${currency} `}${amount}`;
}

/** How long to wait, in the largest unit that reads well: "28 seconds", "5 minutes", "8 hours". */
export function formatWait(seconds: number): string {
  const [n, unit] =
    seconds < 90 ? [seconds, "second"] : seconds < 90 * 60 ? [Math.ceil(seconds / 60), "minute"] : [Math.ceil(seconds / 3600), "hour"];
  return `${n} ${unit}${n === 1 ? "" : "s"}`;
}

/** "3 minutes ago"-style text for the offline banner's last load time. */
export function formatRelativeMinutes(from: DateInput, now: DateInput = new Date()): string {
  const minutes = Math.max(0, Math.round((toDate(now).getTime() - toDate(from).getTime()) / 60_000));
  if (minutes < 1) {
    return "just now";
  }
  if (minutes === 1) {
    return "1 minute ago";
  }
  if (minutes < 60) {
    return `${minutes} minutes ago`;
  }
  const hours = Math.round(minutes / 60);
  return hours === 1 ? "1 hour ago" : `${hours} hours ago`;
}
