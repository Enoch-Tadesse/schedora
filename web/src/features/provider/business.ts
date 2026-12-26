// The selected business for provider screens, and the provider queries.

import { useQuery } from "@tanstack/react-query";
import { useOutletContext } from "react-router-dom";

import type { ApiError, Membership } from "../../lib/api";
import { messages } from "../../lib/messages";
import { providerApi } from "../../lib/providerApi";

export interface BusinessOutlet {
  business: Membership | undefined;
  selectBusiness: (providerId: string) => void;
}

/** The business chosen in the app menu (UFS §2.1); RequireProvider guarantees one exists. */
export function useBusiness(): Membership | undefined {
  return useOutletContext<BusinessOutlet | undefined>()?.business;
}

export const providerKeys = {
  all: (providerId: string) => ["provider", providerId] as const,
  provider: (providerId: string) => ["provider", providerId, "profile"] as const,
  services: (providerId: string, includeDeleted: boolean) =>
    ["provider", providerId, "services", includeDeleted] as const,
  staff: (providerId: string) => ["provider", providerId, "staff"] as const,
  members: (providerId: string) => ["provider", providerId, "members"] as const,
  policies: (providerId: string) => ["provider", providerId, "policies"] as const,
  application: (providerId: string) => ["provider", providerId, "application"] as const,
  setup: (providerId: string) => ["provider", providerId, "setup"] as const,
  link: (providerId: string) => ["provider", providerId, "link"] as const,
};

export function useProvider(providerId: string, enabled = true) {
  return useQuery<Awaited<ReturnType<typeof providerApi.get>>, ApiError>({
    queryKey: providerKeys.provider(providerId),
    queryFn: () => providerApi.get(providerId),
    enabled,
  });
}

export function useServices(providerId: string, includeDeleted = false) {
  return useQuery({
    queryKey: providerKeys.services(providerId, includeDeleted),
    queryFn: async () => (await providerApi.listServices(providerId, includeDeleted)).items,
  });
}

export function useStaff(providerId: string, enabled = true) {
  return useQuery({
    queryKey: providerKeys.staff(providerId),
    queryFn: async () => (await providerApi.listStaff(providerId)).items,
    enabled,
  });
}

export function useMembers(providerId: string, enabled = true) {
  return useQuery({
    queryKey: providerKeys.members(providerId),
    queryFn: async () => (await providerApi.listMembers(providerId)).items,
    enabled,
  });
}

export function usePolicies(providerId: string, enabled = true) {
  return useQuery({
    queryKey: providerKeys.policies(providerId),
    queryFn: async () => (await providerApi.listPolicies(providerId)).items,
    enabled,
  });
}

export const reasonLabels: Record<string, string> = {
  no_staff: messages.reasonNoStaff,
  no_policy: messages.reasonNoPolicy,
  needs_payment_instructions: messages.reasonNeedsPaymentInstructions,
  deleted: messages.reasonDeleted,
};

/** Suggests a link name from the business name: "Hana's Salon" → "hanas-salon". */
export function suggestSlug(name: string): string {
  return name
    .toLowerCase()
    .replace(/['’]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 40);
}

/** Dollar text to minor units: "450" or "450.50" → 45000 or 45050; null when not a valid amount. */
export function dollarsToMinor(raw: string): number | null {
  const t = raw.trim();
  if (!/^\d+(\.\d{1,2})?$/.test(t)) {
    return null;
  }
  const [whole, frac = ""] = t.split(".");
  return Number(whole) * 100 + Number(frac.padEnd(2, "0"));
}

/** Minor units to an editable dollar string: 45000 → "450", 45050 → "450.50". */
export function minorToDollars(minor: number): string {
  const whole = Math.floor(minor / 100);
  const frac = minor % 100;
  return frac === 0 ? String(whole) : `${whole}.${String(frac).padStart(2, "0")}`;
}

/** Whole number from a text field, or null when empty or not an integer. */
export function toInt(raw: string): number | null {
  const t = raw.trim();
  return /^-?\d+$/.test(t) ? Number(t) : null;
}
