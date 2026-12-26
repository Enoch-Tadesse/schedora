import { messages } from "../../lib/messages";
import type { Application } from "../../lib/providerApi";

/** PRV-02's status; null is a business that never applied. */
export function applicationStatus(a: Application | null): string {
  switch (a?.status) {
    case undefined:
      return messages.notSubmitted;
    case "submitted":
      return messages.underReviewStatus;
    case "approved":
      return messages.applicationApproved;
    case "rejected":
      return messages.applicationRejected;
  }
}

export function applicationChip(a: Application | null): string {
  switch (a?.status) {
    case "approved":
      return "chip chip--success";
    case "rejected":
      return "chip chip--warning";
    default:
      return "chip";
  }
}
