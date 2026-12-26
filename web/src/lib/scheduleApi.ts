// Working time and schedule changes (TSP §4.13).

import type { components } from "../api/schema";
import { apiRequest } from "./api";

type Schemas = components["schemas"];
export type Schedule = Schemas["Schedule"];
export type ScheduleRule = Schemas["ScheduleRule"];
export type ScheduleBreak = Schemas["ScheduleBreak"];
export type TimeOff = Schedule["time_off"][number];
export type ScheduleChange = Schemas["ScheduleChange"];
export type SchedulePreview = Schemas["SchedulePreview"];
export type AffectedBooking = Schemas["AffectedBooking"];
export type ScheduleResolution = Schemas["ScheduleResolution"];
export type ScheduleApplied = Schemas["ScheduleApplied"];

const enc = encodeURIComponent;
const base = (providerId: string) => `/v1/providers/${enc(providerId)}`;

export const scheduleApi = {
  /** An empty staffId reads the opening hours. */
  read: (providerId: string, staffId: string, from: string, to: string) =>
    apiRequest<Schedule>(`${base(providerId)}${staffId ? `/staff/${enc(staffId)}` : ""}/schedule?from_date=${from}&to_date=${to}`),
  preview: (providerId: string, changes: ScheduleChange[]) =>
    apiRequest<SchedulePreview>(`${base(providerId)}/schedule-changes/preview`, { method: "POST", body: { changes } }),
  apply: (
    providerId: string,
    body: { changes: ScheduleChange[]; preview_hash: string; resolutions: ScheduleResolution[] },
    idempotencyKey: string,
  ) => apiRequest<ScheduleApplied>(`${base(providerId)}/schedule-changes`, { method: "POST", body, idempotencyKey }),
};
