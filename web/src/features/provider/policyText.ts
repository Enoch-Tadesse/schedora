import { formatMoney } from "../../lib/format";
import type { PolicyVersion } from "../../lib/providerApi";

export const consequenceLabels: Record<string, string> = {
  none: "No consequence",
  deposit_forfeited: "Deposit kept",
  strike: "Strike on the customer's record",
};

export function depositLabel(p: Pick<PolicyVersion, "deposit_type" | "deposit_value">): string {
  switch (p.deposit_type) {
    case "fixed":
      return `${formatMoney(p.deposit_value)} deposit`;
    case "percent":
      return `${p.deposit_value / 100}% deposit`;
    default:
      return "No deposit";
  }
}

/** One line for a policy version: "24 h cutoff, no deposit, 2 reschedules". */
export function policySummary(p: PolicyVersion, isDefault = false): string {
  const parts = [
    `${p.cancellation_cutoff_hours} h cutoff`,
    p.deposit_type === "none" ? "no deposit" : depositLabel(p),
    `${p.reschedule_limit} ${p.reschedule_limit === 1 ? "reschedule" : "reschedules"}`,
  ];
  return `${parts.join(", ")}${isDefault ? " (default)" : ""}`;
}
