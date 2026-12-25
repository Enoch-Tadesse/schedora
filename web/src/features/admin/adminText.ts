import type { Booking } from "../../lib/bookingApi";
import type { CaseType, StoredFile } from "../../lib/adminApi";
import { fillMessage, messages } from "../../lib/messages";

export const QUEUE_KEY = ["admin", "queues"] as const;

/** Each queue's address, name and case type; applications have no case type (ADM-01). */
export const queues = [
  { id: "applications", label: messages.queueApplications, count: "applications" },
  { id: "disputes", label: messages.queueDisputes, count: "disputes" },
  { id: "reports", label: messages.queueReports, count: "provider_failure_reports" },
] as const;
export type QueueId = (typeof queues)[number]["id"];

export function queuePath(id: QueueId): string {
  return `/admin?queue=${id}`;
}

export const caseQueue: Record<CaseType, QueueId> = { dispute: "disputes", provider_failure_report: "reports" };

const DAY = 24;

/** "Waiting 5 hours", and days from the second day on. */
export function waitingText(hours: number): string {
  const whole = Math.floor(hours);
  if (whole < 1) {
    return messages.waitingBriefly;
  }
  const [count, unit] = whole >= 2 * DAY ? [Math.floor(whole / DAY), "day"] : [whole, "hour"];
  return fillMessage(messages.waitingFor, { time: `${count} ${unit}${count === 1 ? "" : "s"}` });
}

const fileKinds: Record<string, string> = { "image/jpeg": "JPEG", "image/png": "PNG", "application/pdf": "PDF" };

/** "PDF, 1.2 MB" */
export function fileText(file: StoredFile): string {
  const size = file.size_bytes >= 1024 * 1024 ? `${(file.size_bytes / 1024 / 1024).toFixed(1)} MB` : `${Math.max(1, Math.round(file.size_bytes / 1024))} KB`;
  return `${fileKinds[file.content_type] ?? file.content_type}, ${size}`;
}

export interface OutcomeText {
  label: string;
  effect: string;
}

export const outcomeTexts: Record<string, OutcomeText> = {
  completed: { label: messages.outcomeCompleted, effect: messages.outcomeCompletedEffect },
  provider_no_show: { label: messages.outcomeProviderNoShow, effect: messages.outcomeProviderNoShowEffect },
  upheld_no_show: { label: messages.outcomeUpheld, effect: messages.outcomeUpheldEffect },
  penalty_removed: { label: messages.outcomePenaltyRemoved, effect: messages.outcomePenaltyRemovedEffect },
  upheld: { label: messages.reportUpheld, effect: messages.reportUpheldEffect },
  rejected: { label: messages.reportRejected, effect: messages.reportRejectedEffect },
};

export const claimTexts: Record<string, string> = {
  attended_served: messages.claimServed,
  attended_provider_absent: messages.claimNotServed,
  penalty_incorrect: messages.claimPenaltyWrong,
};

export const providerStatusTexts: Record<string, string> = {
  applied: "Applied",
  verified: "Verified",
  rejected: "Rejected",
  suspended: "Suspended",
};

export function providerStatusChip(status: string): string {
  return status === "verified" ? "chip chip--success" : status === "applied" ? "chip" : "chip chip--warning";
}

/** What the customer stands to lose: the case turns on it. */
export function penaltyText(b: Booking): string {
  return b.status === "no_show" ? messages.missedNotice : messages.lateCancelNotice;
}
