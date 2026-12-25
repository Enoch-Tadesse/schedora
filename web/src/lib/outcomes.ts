// Central mapping of API outcomes to what the user sees (UFS §2.3).
// Screens never branch on status codes themselves: reads go through
// describeReadError, writes through describeWriteError.

import { ApiError, NetworkError } from "./api";
import { formatWait } from "./format";
import { fillMessage, messages } from "./messages";

export type Outcome =
  | { kind: "auth" }
  | { kind: "not-found" }
  | { kind: "update-required" }
  | { kind: "rate-limited"; retryAfterSeconds: number }
  | { kind: "server"; requestId?: string }
  | { kind: "offline" }
  | { kind: "timeout" }
  | { kind: "conflict"; code: string; message: string }
  | { kind: "invalid"; message: string; fields: Record<string, string> }
  | { kind: "other"; message: string };

const DEFAULT_RETRY_AFTER_SECONDS = 30;

function fieldErrors(details: Record<string, unknown> | undefined): Record<string, string> {
  const fields: Record<string, string> = {};
  const raw = details?.["fields"];
  if (raw && typeof raw === "object" && !Array.isArray(raw)) {
    for (const [name, value] of Object.entries(raw as Record<string, unknown>)) {
      if (typeof value === "string") {
        fields[name] = value;
      }
    }
  }
  return fields;
}

export function classifyError(error: unknown): Outcome {
  if (error instanceof NetworkError) {
    return error.reason === "timeout" ? { kind: "timeout" } : { kind: "offline" };
  }
  if (!(error instanceof ApiError)) {
    return { kind: "server" };
  }
  if (error.code === "VALIDATION_FAILED") {
    return { kind: "invalid", message: error.message, fields: fieldErrors(error.details) };
  }
  switch (error.status) {
    case 401:
      return { kind: "auth" };
    case 404:
      return { kind: "not-found" };
    case 409:
      return { kind: "conflict", code: error.code, message: error.message };
    case 426:
      return { kind: "update-required" };
    case 429:
      return { kind: "rate-limited", retryAfterSeconds: error.retryAfterSeconds ?? DEFAULT_RETRY_AFTER_SECONDS };
    case 503:
      return { kind: "offline" };
    default:
      if (error.status >= 500) {
        return { kind: "server", requestId: error.requestId };
      }
      return { kind: "other", message: error.message };
  }
}

/** What a page should render when its data read fails. */
export type ReadView =
  | { view: "not-found" }
  | { view: "update-required" }
  | { view: "server-error"; requestId?: string }
  | { view: "offline" }
  | { view: "inline"; message: string; retryAfterSeconds?: number }
  | { view: "redirecting" };

export function describeReadError(error: unknown): ReadView {
  const outcome = classifyError(error);
  switch (outcome.kind) {
    case "auth":
      return { view: "redirecting" };
    case "not-found":
      return { view: "not-found" };
    case "update-required":
      return { view: "update-required" };
    case "server":
      return { view: "server-error", requestId: outcome.requestId };
    case "offline":
    case "timeout":
      return { view: "offline" };
    case "rate-limited":
      return {
        view: "inline",
        message: fillMessage(messages.rateLimited, { wait: formatWait(outcome.retryAfterSeconds) }),
        retryAfterSeconds: outcome.retryAfterSeconds,
      };
    case "conflict":
    case "invalid":
    case "other":
      return { view: "inline", message: outcome.message };
  }
}

/** What an action should show inline when its write fails. */
export interface WriteFailure {
  message: string;
  /** Keep the action disabled until this many seconds pass (429). */
  retryAfterSeconds?: number;
  /** Field errors to show next to their fields (400 VALIDATION_FAILED). */
  fields?: Record<string, string>;
  /** The current list or record should be reloaded (404, 409 BOOKING_CHANGED). */
  refresh?: boolean;
  /** The whole app must update (426); the shell shows GLB-05. */
  updateRequired?: boolean;
  /** The user is being sent to sign in. */
  redirecting?: boolean;
}

/** Replaces the server's general text for the given error codes. */
export function rewordError(error: unknown, texts: Partial<Record<string, string>>): unknown {
  const message = error instanceof ApiError ? texts[error.code] : undefined;
  return error instanceof ApiError && message !== undefined
    ? new ApiError(error.status, error.code, message, error.details, error.retryAfterSeconds, error.requestId)
    : error;
}

/** The same when a booking has already moved on. */
export function rewordTransition(error: unknown, message: string): unknown {
  return rewordError(error, { INVALID_TRANSITION: message });
}

export function describeWriteError(error: unknown): WriteFailure {
  const outcome = classifyError(error);
  switch (outcome.kind) {
    case "auth":
      return { message: messages.sessionRevoked, redirecting: true };
    case "not-found":
      return { message: messages.itemGone, refresh: true };
    case "update-required":
      return { message: messages.updateRequired, updateRequired: true };
    case "rate-limited":
      return {
        message: fillMessage(messages.rateLimited, { wait: formatWait(outcome.retryAfterSeconds) }),
        retryAfterSeconds: outcome.retryAfterSeconds,
      };
    case "server":
      return { message: messages.writeFailed };
    case "offline":
      return { message: messages.writesOffline };
    case "timeout":
      return { message: messages.timedOut };
    case "conflict":
      if (outcome.code === "BOOKING_CHANGED") {
        return { message: messages.bookingChanged, refresh: true };
      }
      return outcome.code === "INVALID_TRANSITION"
        ? { message: outcome.message, refresh: true }
        : { message: outcome.message };
    case "invalid":
      return { message: outcome.message, fields: outcome.fields };
    case "other":
      return { message: outcome.message };
  }
}
