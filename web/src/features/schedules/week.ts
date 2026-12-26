// Weekly hours as people read and edit them.

import { messages } from "../../lib/messages";
import type { Schedule, ScheduleBreak, ScheduleRule } from "../../lib/scheduleApi";
import { addDays } from "../booking/choices";

/** A stretch of wall-clock time, HH:MM; an end before the start is on the next day. */
export interface Interval {
  /** 0 is Monday. */
  weekday: number;
  start: string;
  end: string;
}

export const weekdays = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"];

const DAY = 24 * 60;
const WEEK = 7 * DAY;

export function minutes(clock: string): number {
  const [h = "0", m = "0"] = clock.split(":");
  return Number(h) * 60 + Number(m);
}

export const overnight = (i: { start: string; end: string }) => i.start !== "" && i.end !== "" && minutes(i.end) < minutes(i.start);

/** What is wrong with each interval of a week, by its position (UFS PRV-18). */
export function weekProblems(week: Interval[]): Record<number, string> {
  const problems: Record<number, string> = {};
  const taken: Array<{ from: number; to: number }> = [];
  week.forEach((i, n) => {
    if (!i.start || !i.end) {
      problems[n] = messages.enterTimes;
      return;
    }
    if (i.start === i.end) {
      problems[n] = messages.timesDiffer;
      return;
    }
    const from = i.weekday * DAY + minutes(i.start);
    const to = i.weekday * DAY + minutes(i.end) + (overnight(i) ? DAY : 0);
    // Sunday night runs into Monday morning.
    const clash = taken.some((t) => [-WEEK, 0, WEEK].some((shift) => from < t.to + shift && t.from + shift < to));
    if (clash) {
      problems[n] = messages.hoursOverlap;
      return;
    }
    taken.push({ from, to });
  });
  return problems;
}

/** What is wrong with each break inside a working interval (UFS PRV-19). */
export function breakProblems(rule: { start: string; end: string }, breaks: Interval[]): Record<number, string> {
  const start = minutes(rule.start);
  const length = minutes(rule.end) - start + (overnight(rule) ? DAY : 0);
  const fromStart = (clock: string) => (minutes(clock) - start + DAY) % DAY;
  const problems: Record<number, string> = {};
  const taken: Array<{ from: number; to: number }> = [];
  breaks.forEach((b, n) => {
    if (!b.start || !b.end) {
      problems[n] = messages.enterTimes;
      return;
    }
    const from = fromStart(b.start);
    const to = fromStart(b.end);
    if (from >= to || to > length) {
      problems[n] = messages.breakOutside;
      return;
    }
    if (taken.some((t) => from < t.to && t.from < to)) {
      problems[n] = messages.breaksOverlap;
      return;
    }
    taken.push({ from, to });
  });
  return problems;
}

export interface Pattern {
  /** First date it applies to. */
  from: string;
  rules: Array<ScheduleRule & { breaks: ScheduleBreak[] }>;
}

/** The weekly patterns of a schedule, today's first, then each planned change. */
export function patterns(schedule: Schedule): Pattern[] {
  const { from_date: first, to_date: last } = schedule;
  const dates = new Set([first]);
  for (const r of schedule.rules) {
    dates.add(r.effective_from);
    if (r.effective_to) {
      dates.add(addDays(r.effective_to, 1));
    }
  }
  return [...dates]
    .filter((d) => d >= first && d <= last)
    .sort()
    .map((from) => ({
      from,
      rules: schedule.rules
        .filter((r) => r.effective_from <= from && (!r.effective_to || r.effective_to >= from))
        .sort((a, b) => a.weekday - b.weekday || a.start_local.localeCompare(b.start_local))
        .map((r) => ({
          ...r,
          breaks: schedule.breaks.filter((b) => b.rule_id === r.id).sort((a, b) => a.start_local.localeCompare(b.start_local)),
        })),
    }));
}

export const toIntervals = (pattern: Pattern | undefined): Interval[] =>
  (pattern?.rules ?? []).map((r) => ({ weekday: r.weekday, start: r.start_local, end: r.end_local }));
