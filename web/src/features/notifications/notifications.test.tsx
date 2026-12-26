import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import * as push from "../../lib/push";
import { apiError, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import "../../test/pages";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));
vi.mock("../../lib/push", () => ({
  pushState: vi.fn(), turnOn: vi.fn(), turnOff: vi.fn(async () => undefined), refreshDevice: vi.fn(async () => undefined), forgetDevice: vi.fn(async () => undefined),
}));

const money = (amount_minor: number) => ({ amount_minor, currency: "ETB" });
const booking = (change: Record<string, unknown> = {}) => ({
  id: "bkg_1", version: 1, status: "confirmed",
  provider: { id: "prv_1", slug: "selam", name: "Selam Salon", business_phone_e164: "+251911000111" },
  staff: { id: "stf_1", display_name: "Hana" }, service: { id: "svc_1", name: "Haircut", sensitive: false },
  attendee: { id: "att_1", display_name: "Selam" },
  appointment: { start: "2099-06-02T07:00:00Z", end: "2099-06-02T07:45:00Z" }, time_zone: "Africa/Addis_Ababa",
  location: { lat: 9.01, lng: 38.76, landmark: "Post office", sub_city: "Bole", woreda: null },
  snapshot: { price: money(50000), options: [], total: money(50000), deposit: money(0), duration_minutes: 45 },
  policy: { cancellation_cutoff_at: "2099-06-01T07:00:00Z", free_cancel_until: null, late_consequence: "strike", reschedule_limit: 2, reschedules_left: 2 },
  payment_status: "not_required", balance: money(50000), expires_at: null, status_reason: null, awaiting_approval: false,
  arrived_at: null, dispute_until: null, open_report: false, open_dispute: false, arrival_notes: null,
  created_at: "2026-06-01T06:00:00Z", updated_at: "2026-06-01T06:00:00Z", ...change,
});
const note = (id: string, change: Record<string, unknown> = {}) => ({
  id, type: "booking_confirmed", title: `Title ${id}`, body: "Haircut with Hana", deep_link: "/bookings/bkg_1", booking_id: "bkg_1",
  urgent: false, read_at: null, created_at: "2026-06-01T12:00:00Z", ...change,
});
const member = (id: string, name: string, role = "owner") => ({
  id: `mbr_${id}`, role, staff_id: null, provider: { id, name, slug: id, status: "verified", category: "salon" },
});

function open(path: string, handlers: Record<string, FetchHandler> = {}) {
  const mock = stubFetch({
    "/v1/me": () => ok({ id: "usr_1", display_name: "Selam", platform_role: "customer", account_status: "active", identities: [], marketing_opt_in: false }),
    "/v1/me/memberships": () => ok({ items: [] }),
    "/v1/me/strikes": () => ok({ active_count: 0, items: [] }),
    "/v1/me/notifications": () => ok({ items: [], next_cursor: null, unread_count: 0 }),
    "/v1/bookings/bkg_1": () => ok(booking()),
    "/v1/bookings/bkg_1/history": () => ok({ items: [], next_cursor: null }),
    "/v1/bookings/bkg_1/disputes": () => ok({ items: [] }),
    ...handlers,
  });
  renderApp(path);
  return (method: string) => mock.mock.calls.filter(([, init]) => (init?.method ?? "GET") === method).map(([u]) => String(u));
}

beforeEach(() => {
  vi.mocked(push.pushState).mockResolvedValue("off");
  vi.mocked(push.turnOn).mockResolvedValue("on");
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("after the first booking (BKG-07, AC-028)", () => {
  it("explains reminders before the browser asks, once per device", async () => {
    open("/bookings/bkg_1/created");
    const dialog = await screen.findByRole("dialog", { name: messages.turnOnReminders });
    expect(push.turnOn).not.toHaveBeenCalled();
    vi.mocked(push.pushState).mockResolvedValue("on");
    fireEvent.click(within(dialog).getByRole("button", { name: messages.allowReminders }));
    expect(await screen.findByText(messages.remindersOn)).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: messages.turnOnReminders })).not.toBeInTheDocument();
  });

  it("does not come back after Not now", async () => {
    open("/bookings/bkg_1/created");
    fireEvent.click(await screen.findByRole("button", { name: messages.notNow }));
    fireEvent.click(screen.getByRole("link", { name: "View booking" }));
    expect(await screen.findByRole("button", { name: messages.turnOnReminders })).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: messages.turnOnReminders })).not.toBeInTheDocument();
    expect(window.localStorage.getItem("schedora.reminders-offered")).toBe("yes");
  });

  it("shows the iPhone steps instead of the prompt", async () => {
    vi.mocked(push.pushState).mockResolvedValue("install");
    open("/bookings/bkg_1/created");
    expect(await screen.findByRole("dialog", { name: messages.installTitle })).toHaveTextContent(messages.installShare);
  });

  it("keeps the explanation open when saving fails", async () => {
    vi.mocked(push.turnOn).mockRejectedValueOnce(new Error("no"));
    open("/bookings/bkg_1/created");
    fireEvent.click(await screen.findByRole("button", { name: messages.allowReminders }));
    expect(await screen.findByText(messages.remindersFailed)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: messages.retry }));
    expect(await screen.findByText(messages.remindersOn)).toBeInTheDocument();
  });

  it("offers the calendar for confirmed bookings only", async () => {
    vi.mocked(push.pushState).mockResolvedValue("on");
    open("/bookings/bkg_1/created", { "/v1/bookings/bkg_1": () => ok(booking({ status: "pending", awaiting_approval: true })) });
    expect(await screen.findByRole("heading", { name: messages.resultRequested })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: messages.addToCalendar })).not.toBeInTheDocument();
  });
});

describe("account (CUS-11)", () => {
  it("turns reminders on this device off", async () => {
    vi.mocked(push.pushState).mockResolvedValue("on");
    open("/account");
    const button = await screen.findByRole("button", { name: messages.turnOffReminders });
    vi.mocked(push.pushState).mockResolvedValue("off");
    fireEvent.click(button);
    expect(await screen.findByText(messages.remindersOff)).toBeInTheDocument();
    expect(push.turnOff).toHaveBeenCalledOnce();
    expect(await screen.findByRole("button", { name: messages.turnOnReminders })).toBeInTheDocument();
  });

  it("explains a browser that blocks notifications", async () => {
    vi.mocked(push.pushState).mockResolvedValue("denied");
    open("/account");
    fireEvent.click(await screen.findByRole("button", { name: messages.turnOnReminders }));
    expect(screen.getByText(messages.remindersBlocked)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: messages.allowReminders })).not.toBeInTheDocument();
  });
});

describe("inbox (CUS-10)", () => {
  it("marks an item read when it is opened, and pages", async () => {
    const calls = open("/inbox", {
      "/v1/me/notifications": (_init, url) =>
        url.includes("cursor=c1")
          ? ok({ items: [note("ntf_2", { read_at: "2026-06-01T13:00:00Z" })], next_cursor: null, unread_count: 1 })
          : ok({ items: [note("ntf_1")], next_cursor: "c1", unread_count: 1 }),
      "/v1/me/notifications/ntf_1/read": () => ok({}),
    });
    fireEvent.click(await screen.findByRole("button", { name: messages.loadMore }));
    expect(await screen.findByRole("link", { name: "Title ntf_2" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: `${messages.unread}: Title ntf_1` }));
    expect(await screen.findByRole("heading", { name: "Haircut" })).toBeInTheDocument();
    await waitFor(() => expect(calls("POST")).toEqual(["/v1/me/notifications/ntf_1/read"]));
  });

  it("marks everything read, and shows the count in the menu", async () => {
    let unread = 2;
    open("/inbox", {
      "/v1/me/notifications": () => ok({ items: [note("ntf_1", { read_at: unread ? null : "2026-06-01T13:00:00Z" })], next_cursor: null, unread_count: unread }),
      "/v1/me/notifications/read-all": () => {
        unread = 0;
        return ok({ updated: 2 });
      },
    });
    const markAll = await screen.findByRole("button", { name: messages.markAllRead });
    fireEvent.click(screen.getByRole("button", { name: messages.menu }));
    expect(await screen.findByText("2 unread")).toBeInTheDocument();
    fireEvent.click(markAll);
    await waitFor(() => expect(screen.queryByText("2 unread")).not.toBeInTheDocument());
    expect(screen.queryByRole("button", { name: messages.markAllRead })).not.toBeInTheDocument();
  });

  it("says when there is nothing", async () => {
    open("/inbox");
    expect(await screen.findByText(messages.noNotifications)).toBeInTheDocument();
  });
});

describe("in the business area", () => {
  const failure = {
    notification_id: "ntf_1", booking_id: "bkg_9", customer_first_name: "Dawit", customer_phone_e164: "+251911000001", type: "reminder_24h",
    service_name: "Haircut", appointment_start: "2026-06-09T07:00:00Z", failed_at: "2026-06-08T07:30:00Z",
  };
  const businesses = (role = "owner"): Record<string, FetchHandler> => ({
    "/v1/me/memberships": () => ok({ items: [member("prv_1", "First"), member("prv_2", "Second", role)] }),
    "/v1/providers/prv_2/notification-failures": () => ok({ items: [failure], next_cursor: null, time_zone: "Africa/Addis_Ababa" }),
  });

  it("switches to the business a notification names (PRV-37)", async () => {
    open("/business/notifications/failed?business=prv_2", businesses());
    expect(await screen.findByText("Dawit")).toBeInTheDocument();
    expect(screen.getByText("24 hour reminder, not delivered Mon, 8 Jun at 10:30 AM EAT")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Call Dawit" })).toHaveAttribute("href", "tel:+251911000001");
    expect(screen.getByRole("link", { name: messages.openBooking })).toHaveAttribute("href", "/business/calendar?date=2026-06-09&booking=bkg_9");
    expect(window.location.search).toBe("");
    expect(window.localStorage.getItem("schedora.selected-provider")).toBe("prv_2");
  });

  it("is not found for staff, and for a business the person left", async () => {
    open("/business/notifications/failed?business=prv_2", businesses("staff"));
    expect(await screen.findByRole("heading", { name: messages.notFound })).toBeInTheDocument();
  });

  it("does not show another business instead of one the person left", async () => {
    const calls = open("/business/notifications/failed?business=prv_9", businesses());
    expect(await screen.findByRole("heading", { name: messages.notFound })).toBeInTheDocument();
    expect(calls("GET").some((u) => u.includes("notification-failures"))).toBe(false);
  });

  it("says that a request was answered already (UFS 5.10)", async () => {
    open("/business/requests?business=prv_1&notice=handled", { ...businesses(), "/v1/providers/prv_1/booking-requests": () => ok({ items: [], next_cursor: null }) });
    expect(await screen.findByText(messages.alreadyHandled)).toBeInTheDocument();
  });
});

it("signs the device out of push with the account", async () => {
  open("/", { "/v1/auth/logout": () => ok({}) });
  fireEvent.click(await screen.findByRole("button", { name: messages.menu }));
  fireEvent.click(await screen.findByRole("button", { name: messages.signOut }));
  await waitFor(() => expect(push.turnOff).toHaveBeenCalledOnce());
});

describe("signing out this device from the list", () => {
  const session = {
    id: "11111111-1111-4111-8111-111111111111", device_label: "Chrome on Android", ip_prefix: "10.0.0.0/24",
    created_at: "2026-06-01T12:00:00Z", last_used_at: "2026-06-01T12:00:00Z", current: true,
  };
  const page = (revoke: () => Response) =>
    open("/account/devices", { [`/v1/me/sessions/${session.id}`]: revoke, "/v1/me/sessions": () => ok({ items: [session], next_cursor: null }) });

  it("keeps reminders on when it fails", async () => {
    page(() => apiError(500, "INTERNAL", "internal server error"));
    fireEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    expect(await screen.findByText("internal server error")).toBeInTheDocument();
    expect(push.turnOff).not.toHaveBeenCalled();
    expect(push.forgetDevice).not.toHaveBeenCalled();
  });

  it("forgets the browser's subscription when it works", async () => {
    page(() => ok({}));
    fireEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(push.forgetDevice).toHaveBeenCalled());
  });
});
