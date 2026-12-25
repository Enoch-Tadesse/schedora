import type { Booking, HistoryEntry, ServiceSummary } from "../../lib/bookingApi";
import { formatDateTime, formatMoney } from "../../lib/format";
import { fillMessage, messages } from "../../lib/messages";

type Status = Booking["status"];

export const statusLabels: Record<Status, string> = {
  pending: "Requested",
  confirmed: "Confirmed",
  completed: "Completed",
  no_show: "Missed",
  provider_no_show: "Provider did not attend",
  declined: "Declined",
  cancelled: "Cancelled",
  expired: "Expired",
};

type StatusFields = Pick<Booking, "status" | "payment_status" | "awaiting_approval">;

/** Only the deposit is missing: the business has nothing left to answer. */
export function awaitsDeposit(b: StatusFields): boolean {
  return b.status === "pending" && b.payment_status === "awaiting" && !b.awaiting_approval;
}

export function statusLabel(b: StatusFields): string {
  return awaitsDeposit(b) ? "Waiting for deposit" : statusLabels[b.status];
}

export function statusTone(b: Pick<Booking, "status">): string {
  if (b.status === "confirmed" || b.status === "completed") {
    return "chip chip--success";
  }
  return b.status === "pending" ? "chip chip--warning" : "chip";
}

export function resultHeadline(b: Booking): string {
  if (b.status === "confirmed") {
    return messages.resultConfirmed;
  }
  if (b.status === "pending") {
    return awaitsDeposit(b) ? messages.resultDeposit : messages.resultRequested;
  }
  return statusLabel(b);
}

export function deadlineText(b: Booking): string | null {
  if (b.status !== "pending" || !b.expires_at) {
    return null;
  }
  return fillMessage(awaitsDeposit(b) ? messages.payDepositBy : messages.replyBy, {
    deadline: formatDateTime(b.expires_at, b.time_zone),
  });
}

export const paymentLabels: Record<Booking["payment_status"], string> = {
  not_required: "No deposit",
  awaiting: "Awaiting deposit",
  paid: "Paid",
  waived: "Waived",
  released: "Released",
  forfeited: "Forfeited",
  refund_due: "Refund due",
  refunded: "Refunded",
  partly_refunded: "Partly refunded",
};

export function depositText(service: ServiceSummary): string | null {
  switch (service.deposit.type) {
    case "fixed":
      return `${formatMoney(service.deposit.value, service.price.currency)} deposit`;
    case "percent":
      return `${service.deposit.value / 100}% deposit`;
    default:
      return null;
  }
}

/** The cancellation rule in one or two sentences. */
export function cancellationText(cutoffAt: string, consequence: string, zone: string, now = new Date()): string {
  if (consequence === "none") {
    return messages.cancelNoPenalty;
  }
  const deposit = consequence === "deposit_forfeited";
  if (new Date(cutoffAt) < now) {
    return `${messages.cutoffPassed} ${deposit ? messages.lateDepositNow : messages.lateStrikeNow}`;
  }
  const late = deposit ? messages.lateDeposit : messages.lateStrike;
  return `${fillMessage(messages.cancelFreeUntil, { time: formatDateTime(cutoffAt, zone) })} ${late}`;
}

/** The same for a booking, which the business may have moved: then it is free until the start. */
export function cancelTermsText(policy: Booking["policy"], zone: string, now = new Date()): string {
  const { free_cancel_until: free } = policy;
  return free && new Date(free) > now
    ? fillMessage(messages.cancelFreeUntil, { time: formatDateTime(free, zone) })
    : cancellationText(policy.cancellation_cutoff_at, policy.late_consequence, zone, now);
}

export type RescheduleBlock = "status" | "limit" | "cutoff";

/** Why the customer can't move a booking now (UFS J-C07). The server decides; this only shapes the screen. */
export function rescheduleBlock(
  b: { status: Status; start: string; cutoffAt: string; left: number },
  now = new Date(),
): RescheduleBlock | null {
  if (b.status !== "confirmed" || new Date(b.start) <= now) {
    return "status";
  }
  if (b.left <= 0) {
    return "limit";
  }
  return new Date(b.cutoffAt) < now ? "cutoff" : null;
}

export function bookingBlock(b: Booking): RescheduleBlock | null {
  return rescheduleBlock({
    status: b.status,
    start: b.appointment.start,
    cutoffAt: b.policy.cancellation_cutoff_at,
    left: b.policy.reschedules_left,
  });
}

export const blockTexts: Record<RescheduleBlock, string> = {
  status: messages.cannotChange,
  limit: messages.rescheduleLimit,
  cutoff: messages.rescheduleCutoff,
};

export function reschedulesText(count: number): string {
  if (count === 0) {
    return messages.noReschedules;
  }
  return count === 1 ? messages.oneReschedule : fillMessage(messages.manyReschedules, { count });
}

const actionLabels: Record<string, string> = {
  created: "Booked",
  approved: "Approved",
  declined: "Declined",
  cancelled: "Cancelled",
  rescheduled: "Rescheduled",
  expired: "Expired",
  lazy_expired: "Expired",
};

export function historyLabel(entry: HistoryEntry): string {
  const known = actionLabels[entry.action];
  if (known) {
    return known;
  }
  const words = entry.action.replaceAll("_", " ");
  return words.charAt(0).toUpperCase() + words.slice(1);
}

/** "Bole, Woreda 03" */
export function areaText(subCity: string, woreda: string | null): string {
  return woreda ? `${subCity}, ${fillMessage(messages.woreda, { number: woreda })}` : subCity;
}

/** An address that opens the device's own map app at the pin; no map service is embedded. */
export function directionsHref(lat: number, lng: number, userAgent = navigator.userAgent): string {
  const point = `${lat},${lng}`;
  if (/Android/i.test(userAgent)) {
    return `geo:${point}?q=${point}`;
  }
  if (/iPhone|iPad|Macintosh/i.test(userAgent)) {
    return `https://maps.apple.com/?daddr=${point}`;
  }
  return `https://www.openstreetmap.org/?mlat=${lat}&mlon=${lng}#map=17/${lat}/${lng}`;
}
