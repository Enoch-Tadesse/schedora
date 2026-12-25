import { messages } from "../../lib/messages";
import type { SetupItem } from "../../lib/providerApi";

/** Each checklist item's name, what it is for, and where it is done (PRV-03). */
export const setupSteps: Record<SetupItem["key"], { label: string; hint: string; to: string }> = {
  two_step: { label: messages.stepTwoStep, hint: messages.stepTwoStepHint, to: "/verify/setup?return_to=%2Fbusiness%2Fsetup" },
  hours: { label: messages.stepHours, hint: messages.stepHoursHint, to: "/business/schedules" },
  services: { label: messages.stepServices, hint: messages.stepServicesHint, to: "/business/services" },
  staff_eligibility: { label: messages.stepStaff, hint: messages.stepStaffHint, to: "/business/services" },
  policy: { label: messages.stepPolicy, hint: messages.stepPolicyHint, to: "/business/policies" },
  payment_instructions: { label: messages.stepPayment, hint: messages.stepPaymentHint, to: "/business/settings" },
  booking_link: { label: messages.stepLink, hint: messages.stepLinkHint, to: "/business/link" },
  push: { label: messages.stepPush, hint: messages.stepPushHint, to: "/account" },
};
