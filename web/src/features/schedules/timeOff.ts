import { addDays, localDate } from "../booking/choices";
import { localTime } from "../provider/calendar";

export interface TimeOffValues {
  staffId: string;
  kind: "day_off" | "leave" | "manual_block";
  allDay: boolean;
  startDate: string;
  startTime: string;
  endDate: string;
  endTime: string;
  reason: string;
}

/** What the drawer starts with; an absence runs from now to the end of the day. */
export function startValues(staffId: string, absent: boolean, owner: boolean, zone: string, now: number): TimeOffValues {
  const today = localDate(new Date(now), zone);
  return {
    staffId,
    kind: owner ? "leave" : "manual_block",
    allDay: owner && !absent,
    startDate: today,
    startTime: absent ? localTime(now, zone) : "09:00",
    endDate: absent ? addDays(today, 1) : today,
    endTime: absent ? "00:00" : "10:00",
    reason: "",
  };
}

/**
 * Turns whole days on or off. An end at midnight belongs to the day before it:
 * until 00:00 on the 10th is the 9th as a last day.
 */
export function withAllDay(v: TimeOffValues, allDay: boolean): TimeOffValues {
  if (allDay === v.allDay || v.endTime !== "00:00" || v.endDate === "" || (allDay && v.endDate <= v.startDate)) {
    return { ...v, allDay };
  }
  return { ...v, allDay, endDate: addDays(v.endDate, allDay ? -1 : 1) };
}

/** The local start and end that the API reads. */
export function localSpan(v: TimeOffValues): { start: string; end: string } {
  return v.allDay
    ? { start: `${v.startDate}T00:00`, end: `${addDays(v.endDate, 1)}T00:00` }
    : { start: `${v.startDate}T${v.startTime}`, end: `${v.endDate}T${v.endTime}` };
}
