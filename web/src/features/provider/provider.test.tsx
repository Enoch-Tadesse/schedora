import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { Membership, User } from "../../lib/api";
import type { PolicyVersion, Provider, Service } from "../../lib/providerApi";
import { apiError, json, ok, renderApp, stubFetch } from "../../test/harness";
import "../../test/pages";
import { dollarsToMinor, minorToDollars, suggestSlug } from "./business";

vi.mock("../../sw/register", () => ({
  registerServiceWorker: vi.fn(),
  applyServiceWorkerUpdate: vi.fn(),
}));

afterEach(() => {
  vi.unstubAllGlobals();
});

function user(overrides: Partial<User> = {}): User {
  return {
    id: "usr_01",
    display_name: "Abebe Kebede",
    phone_e164: null,
    phone_verified: false,
    email: null,
    email_verified: false,
    platform_role: "customer",
    account_status: "active",
    totp_enrolled: true,
    marketing_opt_in: false,
    identities: [],
    created_at: "2026-06-01T12:00:00Z",
    ...overrides,
  };
}

function membership(role: Membership["role"]): Membership {
  return {
    id: "mbr_1",
    provider: { id: "prv_1", slug: "selam-salon", name: "Selam Salon", status: "verified" },
    role,
    staff_id: role === "staff" ? "stf_1" : null,
  };
}

function service(overrides: Partial<Service> = {}): Service {
  return {
    id: "svc_1",
    name: "Haircut",
    description: null,
    arrival_notes: null,
    duration_minutes: 45,
    buffer_before_minutes: 0,
    buffer_after_minutes: 10,
    price: { amount_minor: 50000, currency: "ETB" },
    sensitive: false,
    policy_version_id: null,
    options: [],
    eligible_staff_ids: ["stf_1"],
    bookable: true,
    not_bookable_reasons: [],
    deleted_at: null,
    ...overrides,
  };
}

function policy(overrides: Partial<PolicyVersion> = {}): PolicyVersion {
  return {
    id: "pol_1",
    cancellation_cutoff_hours: 24,
    late_cancel_consequence: "strike",
    reschedule_limit: 2,
    deposit_type: "none",
    deposit_value: 0,
    created_by: "usr_01",
    created_at: "2026-06-01T12:00:00Z",
    in_use_as_default: true,
    override_service_ids: [],
    ...overrides,
  };
}

const provider = { id: "prv_1", category: "salon", default_policy_version_id: "pol_1" } as Provider;

function signedIn(role: Membership["role"] | null, extra: Record<string, Parameters<typeof stubFetch>[0][string]> = {}) {
  return stubFetch({
    "/v1/me": () => ok(user()),
    "/v1/me/memberships": () => ok({ items: role ? [membership(role)] : [] }),
    ...extra,
  });
}

function bodyOf(init: RequestInit | undefined): Record<string, unknown> {
  return JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
}

describe("provider helpers", () => {
  it("suggests a link name from the business name", () => {
    expect(suggestSlug("Hana's Salon & Spa")).toBe("hanas-salon-spa");
    expect(suggestSlug("  --Bole  Barbers-- ")).toBe("bole-barbers");
    expect(suggestSlug("x".repeat(60))).toHaveLength(40);
  });

  it("converts birr text to minor units and back", () => {
    expect(dollarsToMinor("450")).toBe(45000);
    expect(dollarsToMinor("450.5")).toBe(45050);
    expect(dollarsToMinor("0")).toBe(0);
    expect(dollarsToMinor("-1")).toBeNull();
    expect(dollarsToMinor("4.555")).toBeNull();
    expect(dollarsToMinor("")).toBeNull();
    expect(minorToDollars(45000)).toBe("450");
    expect(minorToDollars(45005)).toBe("450.05");
  });
});

describe("PRV-01 Register your business", () => {
  it("checks step 1 before moving on", async () => {
    signedIn(null);
    renderApp("/business/new");
    fireEvent.click(await screen.findByRole("button", { name: "Continue" }));
    expect(await screen.findByText("Enter the business name")).toBeInTheDocument();
    expect(screen.getByText("Use 3 to 40 lowercase letters, digits or hyphens")).toBeInTheDocument();
  });

  it("sends a taken link name back to step 1 with a field error", async () => {
    const fetchMock = signedIn(null, {
      "/v1/providers": () =>
        json(409, {
          success: false,
          error: { code: "SLUG_TAKEN", message: "That link name is taken.", details: { fields: { slug: "is taken" } } },
        }),
    });
    renderApp("/business/new");
    fireEvent.change(await screen.findByLabelText("Business name"), { target: { value: "Selam Salon" } });
    fireEvent.change(screen.getByLabelText("Business phone"), { target: { value: "+12125550111" } });
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));

    expect(await screen.findByText("Step 2 of 2")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Latitude"), { target: { value: "9.01" } });
    fireEvent.change(screen.getByLabelText("Longitude"), { target: { value: "38.76" } });
    fireEvent.change(screen.getByLabelText("Landmark directions"), { target: { value: "Near the post office" } });
    fireEvent.change(screen.getByLabelText("Neighborhood"), { target: { value: "SoHo" } });
    fireEvent.click(screen.getByRole("button", { name: "Create business" }));

    expect(await screen.findByText("This link name is taken")).toBeInTheDocument();
    expect(screen.getByText("Step 1 of 2")).toBeInTheDocument();
    const call = fetchMock.mock.calls.find(([url]) => String(url) === "/v1/providers");
    expect(bodyOf(call?.[1])).toMatchObject({
      name: "Selam Salon",
      slug: "selam-salon",
      location: { lat: 9.01, lng: 38.76 },
    });
  });
});

describe("PRV-22 Services", () => {
  it("shows why a service cannot be booked", async () => {
    signedIn("owner", {
      "/v1/providers/prv_1/services": () =>
        ok({
          items: [
            service({ id: "svc_2", name: "Braids", eligible_staff_ids: [], bookable: false, not_bookable_reasons: ["no_staff"] }),
          ],
        }),
      "/v1/providers/prv_1": () => ok(provider),
      "/v1/providers/prv_1/policies": () => ok({ items: [policy()], next_cursor: null }),
    });
    renderApp("/business/services");
    const row = (await screen.findByText("Braids")).closest("li") as HTMLElement;
    expect(within(row).getByText("No staff")).toBeInTheDocument();
    expect(within(row).getByText("Not bookable", { selector: "[data-slot='badge']" })).toBeInTheDocument();
  });

  it("invites owners to add the first service", async () => {
    signedIn("owner", {
      "/v1/providers/prv_1/services": () => ok({ items: [] }),
      "/v1/providers/prv_1": () => ok(provider),
      "/v1/providers/prv_1/policies": () => ok({ items: [], next_cursor: null }),
    });
    renderApp("/business/services");
    expect(await screen.findByRole("heading", { name: "Add your first service." })).toBeInTheDocument();
  });
});

describe("PRV-24 and PRV-25 Policies", () => {
  it("creates a version and makes it the default", async () => {
    const fetchMock = signedIn("owner", {
      "/v1/providers/prv_1/policies": (init) =>
        init?.method === "POST" ? json(201, { success: true, data: policy({ id: "pol_2" }) }) : ok({ items: [], next_cursor: null }),
      "/v1/providers/prv_1/services": () => ok({ items: [] }),
      "/v1/providers/prv_1/default-policy": () => ok(provider),
    });
    renderApp("/business/policies");
    expect(await screen.findByRole("heading", { name: "Create a policy to take bookings." })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "New version" }));
    const dialog = await screen.findByRole("dialog", { name: "New policy version" });
    fireEvent.change(within(dialog).getByLabelText(/Cancellation cutoff/), { target: { value: "48" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const created = fetchMock.mock.calls.find(([url, init]) => String(url).endsWith("/policies") && init?.method === "POST");
    expect(bodyOf(created?.[1])).toEqual({
      cancellation_cutoff_hours: 48,
      late_cancel_consequence: "none",
      reschedule_limit: 2,
      deposit_type: "none",
      deposit_value: 0,
    });
    const madeDefault = fetchMock.mock.calls.find(([url]) => String(url).endsWith("/default-policy"));
    expect(bodyOf(madeDefault?.[1])).toEqual({ policy_version_id: "pol_2" });
  });

  it("checks the platform maximums before sending", async () => {
    const fetchMock = signedIn("owner", {
      "/v1/providers/prv_1/policies": () => ok({ items: [policy()], next_cursor: null }),
      "/v1/providers/prv_1/services": () => ok({ items: [] }),
    });
    renderApp("/business/policies");
    fireEvent.click(await screen.findByRole("button", { name: "New version" }));
    const dialog = await screen.findByRole("dialog", { name: "New policy version" });
    fireEvent.change(within(dialog).getByLabelText(/Cancellation cutoff/), { target: { value: "73" } });
    fireEvent.change(within(dialog).getByLabelText("Deposit"), { target: { value: "percent" } });
    fireEvent.change(within(dialog).getByLabelText("Deposit (%)"), { target: { value: "60" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create" }));
    expect(await within(dialog).findByText("Use 0 to 72 hours")).toBeInTheDocument();
    expect(within(dialog).getByText("Use more than 0 and up to 50%")).toBeInTheDocument();
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false);
  });

  it("shows GLB-06 to a receptionist", async () => {
    signedIn("receptionist");
    renderApp("/business/policies");
    expect(await screen.findByRole("heading", { name: "We couldn't find that page." })).toBeInTheDocument();
  });
});

describe("PRV-26 to PRV-28 Team", () => {
  it("requires a staff calendar for the staff role and shows the link", async () => {
    const fetchMock = signedIn("owner", {
      "/v1/providers/prv_1/staff": () =>
        ok({ items: [{ id: "stf_1", display_name: "Hana", service_ids: [], membership_id: null, schedule_version: 0 }] }),
      "/v1/providers/prv_1/members": () =>
        ok({
          items: [
            { membership_id: "mbr_1", user: { id: "usr_01", display_name: "Abebe Kebede" }, role: "owner", staff_id: null, created_at: "2026-06-01T12:00:00Z" },
          ],
        }),
      "/v1/providers/prv_1/member-invites": () =>
        json(201, { success: true, data: { invite_url: "https://schedora.et/invites/member/tok", expires_at: "2026-06-08T12:00:00Z" } }),
    });
    renderApp("/business/team");
    expect(await screen.findByText("Abebe Kebede (you)")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Invite a member" }));
    const dialog = await screen.findByRole("dialog", { name: "Invite a member" });
    fireEvent.change(within(dialog).getByLabelText("Role"), { target: { value: "staff" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create link" }));
    expect(await within(dialog).findByText("Choose a staff calendar for the staff role")).toBeInTheDocument();

    fireEvent.change(within(dialog).getByLabelText("Staff calendar"), { target: { value: "stf_1" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create link" }));
    const link = await screen.findByLabelText("Link");
    expect(link).toHaveValue("https://schedora.et/invites/member/tok");
    const call = fetchMock.mock.calls.find(([url]) => String(url).endsWith("/member-invites"));
    expect(bodyOf(call?.[1])).toEqual({ role: "staff", staff_id: "stf_1" });
  });

  it("says how long to wait when the day's invites are used up", async () => {
    signedIn("owner", {
      "/v1/providers/prv_1/staff": () => ok({ items: [] }),
      "/v1/providers/prv_1/members": () => ok({ items: [] }),
      "/v1/providers/prv_1/member-invites": () => apiError(429, "RATE_LIMITED", "Too many requests.", { "Retry-After": "8640" }),
    });
    renderApp("/business/team");
    fireEvent.click(await screen.findByRole("button", { name: "Invite a member" }));
    const dialog = await screen.findByRole("dialog", { name: "Invite a member" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Create link" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Too many attempts. Try again in 3 hours.");
  });

  it("explains LAST_OWNER when removing the only owner", async () => {
    signedIn("owner", {
      "/v1/providers/prv_1/staff": () => ok({ items: [] }),
      "/v1/providers/prv_1/members": () =>
        ok({
          items: [
            { membership_id: "mbr_1", user: { id: "usr_01", display_name: "Abebe Kebede" }, role: "owner", staff_id: null, created_at: "2026-06-01T12:00:00Z" },
          ],
        }),
      "/v1/providers/prv_1/members/mbr_1": () => apiError(409, "LAST_OWNER", "A business needs an owner."),
    });
    renderApp("/business/team");
    fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
    const dialog = await screen.findByRole("dialog", { name: "Remove Abebe Kebede?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove" }));
    expect(await within(dialog).findByText("Add another owner first")).toBeInTheDocument();
  });
});

describe("PRV-29 Accept member invite", () => {
  it("says an unknown or expired invite is not valid", async () => {
    signedIn(null, { "/v1/member-invites/expired": () => apiError(404, "NOT_FOUND", "Not found.") });
    renderApp("/invites/member/expired");
    expect(await screen.findByRole("heading", { name: "This invite is not valid or has expired." })).toBeInTheDocument();
  });

  it("joins and opens the provider area", async () => {
    const fetchMock = signedIn(null, {
      "/v1/member-invites/tok": () =>
        ok({ provider_name: "Selam Salon", role: "receptionist", staff_display_name: null, expires_at: "2026-06-08T12:00:00Z" }),
      "/v1/member-invites/tok/accept": () => ok(membership("receptionist")),
    });
    renderApp("/invites/member/tok");
    expect(await screen.findByRole("heading", { name: "Join Selam Salon" })).toBeInTheDocument();
    signedIn("receptionist", {
      "/v1/member-invites/tok/accept": () => ok(membership("receptionist")),
    });
    fireEvent.click(screen.getByRole("button", { name: "Join" }));
    expect(await screen.findByRole("heading", { name: "Calendar" })).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalled();
  });
});
