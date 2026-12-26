// Areas, addresses and role-based destinations (UFS §2.1, §3.2).

import type { IconName } from "../components/Icon";
import type { Membership, User } from "../lib/api";

export type Area = "customer" | "provider" | "admin";
export type ProviderRole = Membership["role"];

/** Each area's primary page: PUB-01, PRV-04, ADM-01. */
export const areaHome: Record<Area, string> = {
  customer: "/",
  provider: "/business/calendar",
  admin: "/admin",
};

/** Area by address: /business is the Provider area, /admin the Admin area, the rest is Customer. */
export function areaForPath(pathname: string): Area {
  if (pathname === "/business/new" || pathname.startsWith("/business/new?")) {
    // PRV-01 Register your business is a customer action.
    return "customer";
  }
  if (pathname === "/business" || pathname.startsWith("/business/")) {
    return "provider";
  }
  if (pathname === "/admin" || pathname.startsWith("/admin/")) {
    return "admin";
  }
  return "customer";
}

/** The inbox belongs to every area, so a link to it says which one it was opened from. */
export function areaForLocation({ pathname, state }: { pathname: string; state: unknown }): Area {
  if (pathname === "/inbox" && typeof state === "object" && state !== null && "area" in state) {
    const { area } = state;
    if (area === "provider" || area === "admin") {
      return area;
    }
  }
  return areaForPath(pathname);
}

export interface Destination {
  id: string;
  label: string;
  to: string;
  icon: IconName;
}

// Screens that are not built yet have an address (AppRoutes) but no menu entry.
const customerSignedIn: Destination[] = [
  { id: "PUB-01", label: "Home", to: "/", icon: "home" },
  { id: "CUS-01", label: "My bookings", to: "/bookings", icon: "calendar" },
  { id: "CUS-10", label: "Inbox", to: "/inbox", icon: "inbox" },
  { id: "CUS-11", label: "Account", to: "/account", icon: "user" },
];

const guest: Destination[] = [{ id: "PUB-01", label: "Home", to: "/", icon: "home" }];

const inbox: Destination = { id: "CUS-10", label: "Inbox", to: "/inbox", icon: "inbox" };

const provider = {
  calendar: { id: "PRV-04", label: "Calendar", to: "/business/calendar", icon: "calendar" },
  requests: { id: "PRV-08", label: "Requests", to: "/business/requests", icon: "requests" },
  schedules: { id: "PRV-17", label: "Schedules", to: "/business/schedules", icon: "schedule" },
  services: { id: "PRV-22", label: "Services", to: "/business/services", icon: "services" },
  policies: { id: "PRV-24", label: "Policies", to: "/business/policies", icon: "policy" },
  team: { id: "PRV-26", label: "Team", to: "/business/team", icon: "team" },
  failed: { id: "PRV-37", label: "Failed notifications", to: "/business/notifications/failed", icon: "bellOff" },
  settings: { id: "PRV-38", label: "Business settings", to: "/business/settings", icon: "settings" },
  link: { id: "PRV-39", label: "Booking link and QR", to: "/business/link", icon: "link" },
  setup: { id: "PRV-03", label: "Setup checklist", to: "/business/setup", icon: "checklist" },
  application: { id: "PRV-02", label: "Application", to: "/business/application", icon: "file" },
} satisfies Record<string, Destination>;

const admin: Destination[] = [
  { id: "ADM-01", label: "Queues", to: "/admin", icon: "queue" },
  inbox,
];

/** Until verified, owners also see PRV-02 Application and PRV-03 Setup checklist (TSP providers.status). */
const UNVERIFIED_STATUSES = new Set(["applied", "rejected"]);

/** Where a business opens: owners finish the setup before the calendar matters. */
export function businessHome(membership: Membership | undefined): string {
  return membership?.role === "owner" && UNVERIFIED_STATUSES.has(membership.provider.status) ? "/business/setup" : areaHome.provider;
}

export function providerDestinations(membership: Membership): Destination[] {
  switch (membership.role) {
    case "owner": {
      const list: Destination[] = [
        provider.calendar,
        provider.requests,
        provider.schedules,
        provider.services,
        provider.policies,
        provider.team,
        provider.failed,
        provider.settings,
        provider.link,
      ];
      if (UNVERIFIED_STATUSES.has(membership.provider.status)) {
        list.unshift(provider.application, provider.setup);
      }
      list.push(inbox);
      return list;
    }
    case "receptionist":
      return [
        provider.calendar,
        provider.requests,
        provider.schedules,
        provider.services,
        provider.failed,
        provider.link,
        inbox,
      ];
    case "staff": {
      const list: Destination[] = [provider.calendar, provider.schedules];
      if (membership.staff_id) {
        list.push({
          id: "PRV-27",
          label: "My staff page",
          to: `/business/team/staff/${encodeURIComponent(membership.staff_id)}`,
          icon: "user",
        });
      }
      list.push(inbox);
      return list;
    }
  }
}

export interface MenuModel {
  areas: Area[];
  destinations: Destination[];
  /** PRV-01 for customers who own no business. */
  showRegisterBusiness: boolean;
}

export function menuModel(
  area: Area,
  user: User | null | undefined,
  memberships: Membership[] | undefined,
  selected: Membership | undefined,
): MenuModel {
  if (!user) {
    return { areas: [], destinations: guest, showRegisterBusiness: false };
  }
  const live = memberships ?? [];
  const areas: Area[] = ["customer"];
  if (live.length > 0) {
    areas.push("provider");
  }
  if (user.platform_role === "admin") {
    areas.push("admin");
  }
  const ownsBusiness = live.some((m) => m.role === "owner");
  let destinations = customerSignedIn;
  if (area === "provider" && selected) {
    destinations = providerDestinations(selected);
  } else if (area === "admin" && user.platform_role === "admin") {
    destinations = admin;
  }
  return { areas, destinations, showRegisterBusiness: area === "customer" && !ownsBusiness };
}

export const areaLabels: Record<Area, string> = {
  customer: "Customer",
  provider: "Provider",
  admin: "Admin",
};

export const roleLabels: Record<ProviderRole, string> = {
  owner: "Owner",
  receptionist: "Receptionist",
  staff: "Staff",
};
