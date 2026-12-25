import { formatDate, formatDateTime, formatTimeRange } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";
import type { AffectedBooking, TimeOff } from "../../lib/scheduleApi";
import { addDays, localDate } from "../booking/choices";
import { localTime } from "../provider/calendar";

export const kindLabels: Record<TimeOff["kind"], string> = {
  day_off: messages.dayOff,
  leave: messages.leave,
  manual_block: messages.manualBlock,
  holiday: messages.publicHoliday,
};

export const affectedReasons: Record<AffectedBooking["reason"], string> = {
  outside_hours: messages.whyOutsideHours,
  time_off: messages.whyTimeOff,
  not_eligible: messages.whyNotEligible,
  staff_removed: messages.whyStaffRemoved,
};

/** A local date on its own, whatever the zone of the reader. */
export const dateText = (date: string) => formatDate(`${date}T12:00:00Z`, "UTC", "short");

/** "Tue, 9 Jun", "Tue, 9 Jun to Fri, 12 Jun", or with times when it is not whole days. */
export function spanText(during: { start: string; end: string }, zone: string): string {
  const start = Date.parse(during.start);
  const end = Date.parse(during.end);
  const first = localDate(new Date(start), zone);
  if (localTime(start, zone) === "00:00" && localTime(end, zone) === "00:00") {
    const last = addDays(localDate(new Date(end), zone), -1);
    return first === last ? dateText(first) : `${dateText(first)} to ${dateText(last)}`;
  }
  if (localDate(new Date(end), zone) === first) {
    return `${dateText(first)}, ${formatTimeRange(start, end, zone)}`;
  }
  return `${formatDateTime(start, zone)} to ${formatDateTime(end, zone)}`;
}

export const ofName = (template: string, name: string, more: Record<string, string> = {}) => fillMessage(template, { name, ...more });
