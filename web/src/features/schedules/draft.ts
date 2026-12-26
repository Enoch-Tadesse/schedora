// A change on its way from an editor to the review. It lives in the history
// entry, so Back finds the editor as it was and a refresh keeps the review.

import type { ScheduleChange } from "../../lib/scheduleApi";
import type { TimeOffValues } from "./timeOff";
import type { Interval } from "./week";

export type Editor =
  | { kind: "hours"; staffId: string; from?: string; rules?: Interval[] }
  | { kind: "breaks"; staffId: string; ruleId: string; breaks?: Interval[] }
  | { kind: "time-off"; staffId: string; absent?: boolean; values?: TimeOffValues };

export interface SchedulesState {
  editor?: Editor;
  /** Set once the editor's change is under review. */
  draftId?: string;
}

export interface Draft {
  id: string;
  providerId: string;
  summary: string[];
  changes: ScheduleChange[];
  /** Where to go once it is applied. */
  back: string;
}

export const REVIEW_PATH = "/business/schedules/review";

export function newDraft(draft: Omit<Draft, "id">): Draft {
  return { ...draft, id: crypto.randomUUID() };
}

/** Drafts applied in this visit: Back must not offer them a second time. */
const applied = new Set<string>();
export const markApplied = (id: string) => void applied.add(id);
export const wasApplied = (id: string | undefined) => id !== undefined && applied.has(id);
