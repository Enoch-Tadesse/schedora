const labels: Record<string, string> = {
  booking_confirmed: "Confirmation",
  request_declined: "Declined request",
  request_expired: "Expired request",
  deposit_due: "Deposit needed",
  deposit_expired: "Expired booking",
  reminder_24h: "24 hour reminder",
  reminder_2h: "2 hour reminder",
  booking_moved: "New time",
  booking_changed: "Changed booking",
  booking_shortened: "Shorter appointment",
  booking_cancelled: "Cancellation",
  marked_missed: "Missed appointment",
  late_cancel_penalty: "Late cancellation",
};

/** What the message that did not arrive was about. */
export function failureLabel(type: string): string {
  return labels[type] ?? "Message";
}
