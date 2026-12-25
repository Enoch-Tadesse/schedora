import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import { apiError, json, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import { cancelTermsText, rescheduleBlock } from "./bookingText";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));

const money = (amount_minor: number) => ({ amount_minor, currency: "ETB" });
const TEN = "2026-06-09T07:00:00Z"; // 10:00 AM in Addis Ababa
const ELEVEN = "2026-06-09T08:00:00Z";
const CUTOFF = "2026-06-08T07:00:00Z";
const zone = "Africa/Addis_Ababa";

const booking = {
  id: "bkg_1",
  version: 1,
  status: "confirmed",
  provider: { id: "prv_1", slug: "bole-hair", name: "Bole Hair Studio", business_phone_e164: "+251911000111" },
  staff: { id: "stf_1", display_name: "Hana" },
  service: { id: "svc_1", name: "Haircut", sensitive: false },
  attendee: { id: "att_1", display_name: "Selam" },
  appointment: { start: TEN, end: "2026-06-09T07:45:00Z" },
  time_zone: zone,
  location: { lat: 9.01, lng: 38.76, landmark: "Next to the Bole post office", sub_city: "Bole", woreda: null },
  snapshot: { price: money(50000), options: [{ id: "opt_1", name: "Wash" }], total: money(50000), deposit: money(0), duration_minutes: 45 },
  policy: { cancellation_cutoff_at: CUTOFF, free_cancel_until: null as string | null, late_consequence: "strike", reschedule_limit: 2, reschedules_left: 2 },
  payment_status: "not_required",
  balance: money(50000),
  expires_at: null,
  status_reason: null,
  awaiting_approval: false,
  arrival_notes: null,
};
const page = {
  id: "prv_1",
  slug: "bole-hair",
  services: [{ id: "svc_1", eligible_staff_ids: ["stf_1", "stf_2"], options: [] }],
  staff: [
    { id: "stf_1", display_name: "Hana" },
    { id: "stf_2", display_name: "Dawit" },
    { id: "stf_3", display_name: "Sara" },
  ],
};
const managed = {
  version: 1,
  status: "confirmed",
  attendee_first_name: "Selam",
  service_name: "Haircut",
  appointment: booking.appointment,
  time_zone: zone,
  provider_name: "Bole Hair Studio",
  landmark: "Next to the Bole post office",
  location: { lat: 9.01, lng: 38.76 },
  cancellation_cutoff_at: CUTOFF,
  free_cancel_until: null as string | null,
  reschedules_left: 2,
};
const times = (staff_ids: string[]) =>
  ok({ time_zone: zone, days: [{ local_date: "2026-06-09", slots: [{ start: ELEVEN, end: ELEVEN, staff_ids }] }] });
const user = { id: "usr_1", display_name: "Selam", phone_e164: null, platform_role: "none", identities: [] };

const MOVE = "/v1/bookings/bkg_1/reschedule";
const PAGE = "/bookings/bkg_1/reschedule";

function open(path: string, handlers: Record<string, FetchHandler> = {}) {
  const mock = stubFetch({
    "/v1/me": () => ok(user),
    "/v1/me/memberships": () => ok({ items: [] }),
    "/v1/bookings/bkg_1": () => ok(booking),
    "/v1/bookings/bkg_1/history": () => ok({ items: [], next_cursor: null }),
    "/v1/public/providers/bole-hair": () => ok(page),
    "/v1/providers/prv_1/availability": () => times(["stf_1"]),
    ...handlers,
  });
  renderApp(path);
  const calls = (url: string) => mock.mock.calls.filter(([u]) => String(u).split("?")[0] === url);
  return { calls, sent: (url: string) => calls(url).map(([, init]) => JSON.parse(String(init?.body)) as unknown) };
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  vi.setSystemTime(new Date("2026-06-01T06:00:00Z"));
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const pick = async () => fireEvent.click(await screen.findByRole("button", { name: "11:00 AM EAT" }));
const confirm = () => fireEvent.click(screen.getByRole("button", { name: messages.confirmNewTime }));

describe("reschedule rules on screen", () => {
  const b = { status: "confirmed" as const, start: TEN, cutoffAt: CUTOFF, left: 1 };
  it.each([
    ["in time", b, "2026-06-08T06:59:59Z", null],
    ["exactly at the cutoff", b, CUTOFF, null],
    ["after the cutoff", b, "2026-06-08T07:00:01Z", "cutoff"],
    ["none left", { ...b, left: 0 }, "2026-06-01T00:00:00Z", "limit"],
    ["started", b, TEN, "status"],
    ["a request", { ...b, status: "pending" as const }, "2026-06-01T00:00:00Z", "status"],
  ])("%s", (_name, booking, now, want) => {
    expect(rescheduleBlock(booking, new Date(now))).toBe(want);
  });

  it("says that a booking the business moved is free to cancel until it starts", () => {
    const policy = { ...booking.policy, late_consequence: "strike" as const, free_cancel_until: TEN };
    expect(cancelTermsText(policy, zone, new Date("2026-06-09T06:00:00Z"))).toMatch(/^Free cancellation until .*10:00 AM EAT because the business changed/);
    expect(cancelTermsText({ ...policy, free_cancel_until: null }, zone, new Date("2026-06-09T06:00:00Z"))).toContain(messages.cutoffPassed);
  });
});

describe("reschedule (CUS-03)", () => {
  it("moves the booking in one step from its detail page", async () => {
    const moved = { ...booking, version: 2, appointment: { start: ELEVEN, end: "2026-06-09T08:45:00Z" } };
    let current: unknown = booking;
    const { sent, calls } = open("/bookings/bkg_1", {
      "/v1/bookings/bkg_1": () => ok(current),
      [MOVE]: () => ok((current = moved)),
    });
    fireEvent.click(await screen.findByRole("link", { name: messages.reschedule }));
    await pick();
    confirm();
    expect(await screen.findByText(messages.rescheduled)).toBeInTheDocument();
    expect(await screen.findByText(/11:00 AM to 11:45 AM EAT/)).toBeInTheDocument();
    expect(window.location.pathname).toBe("/bookings/bkg_1");
    expect(sent(MOVE)).toEqual([{ expected_version: 1, start: ELEVEN }]);
    expect(String(calls("/v1/providers/prv_1/availability")[0]?.[0])).toContain("staff_id=stf_1");
    expect(String(calls("/v1/providers/prv_1/availability")[0]?.[0])).toContain("option_ids=opt_1");
  });

  it("offers the staff who do the service, and keeps the current one when anyone will do", async () => {
    let free = ["stf_2", "stf_1"];
    const { sent } = open(PAGE, {
      "/v1/providers/prv_1/availability": () => times(free),
      [MOVE]: () => apiError(409, "SLOT_UNAVAILABLE", "x"),
    });
    const select = await screen.findByLabelText("Staff");
    await waitFor(() =>
      expect(within(select).getAllByRole("option").map((o) => o.textContent)).toEqual(["Hana (current)", "Dawit", messages.anyStaff]),
    );
    fireEvent.change(select, { target: { value: "" } });
    await pick();
    confirm();
    expect(await screen.findByText(messages.slotTaken)).toBeInTheDocument();
    free = ["stf_2"];
    fireEvent.change(select, { target: { value: "stf_2" } });
    await pick();
    confirm();
    await waitFor(() => expect(sent(MOVE)).toHaveLength(2));
    expect(sent(MOVE)).toEqual([
      { expected_version: 1, start: ELEVEN },
      { expected_version: 1, start: ELEVEN, staff_id: "stf_2" },
    ]);
  });

  it("links to the booking that is in the way", async () => {
    open(PAGE, {
      [MOVE]: () => json(409, { success: false, error: { code: "ATTENDEE_OVERLAP", message: "x", details: { booking_id: "bkg_9" } } }),
    });
    await pick();
    confirm();
    expect(await screen.findByText("Selam already has an appointment at this time")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: messages.viewThatBooking })).toHaveAttribute("href", "/bookings/bkg_9");
  });

  it("offers to cancel instead once the cutoff has passed", async () => {
    open(PAGE, { [MOVE]: () => apiError(422, "RESCHEDULE_CUTOFF_PASSED", "x") });
    await pick();
    confirm();
    expect(await screen.findByText(messages.rescheduleCutoff)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: messages.cancelInstead }));
    expect(await screen.findByRole("dialog", { name: messages.cancelBooking })).toBeInTheDocument();
  });

  it("says so at once when no reschedules are left", async () => {
    open(PAGE, { "/v1/bookings/bkg_1": () => ok({ ...booking, policy: { ...booking.policy, reschedules_left: 0 } }) });
    expect(await screen.findByText(messages.rescheduleLimit)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: messages.confirmNewTime })).not.toBeInTheDocument();
  });

  it("reloads a booking that changed meanwhile", async () => {
    let reads = 0;
    open(PAGE, {
      "/v1/bookings/bkg_1": () => ok(reads++ === 0 ? booking : { ...booking, version: 2, status: "cancelled" }),
      [MOVE]: () => apiError(409, "BOOKING_CHANGED", "x"),
    });
    await pick();
    confirm();
    fireEvent.click(await screen.findByRole("button", { name: messages.refresh }));
    expect(await screen.findByText("Cancelled")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/bookings/bkg_1");
  });

  it("returns to the booking with the reason when it can't be moved", async () => {
    open(PAGE, { "/v1/bookings/bkg_1": () => ok({ ...booking, status: "pending", awaiting_approval: true }) });
    expect(await screen.findByText(messages.cannotChange)).toBeInTheDocument();
    expect(await screen.findByText(messages.requestsFixed)).toBeInTheDocument();
    expect(window.location.pathname).toBe("/bookings/bkg_1");
  });

  it("hides Reschedule after the cutoff", async () => {
    vi.setSystemTime(new Date("2026-06-08T08:00:00Z"));
    open("/bookings/bkg_1");
    expect(await screen.findByText(messages.rescheduleCutoff)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: messages.reschedule })).not.toBeInTheDocument();
  });
});

describe("manage link (MNG-01 to MNG-04)", () => {
  const guest: Record<string, FetchHandler> = { "/v1/me": () => apiError(401, "UNAUTHENTICATED", "Sign in.") };
  const LINK = "/v1/manage/tok1";

  it("moves the booking for a guest and hands over the new link", async () => {
    let used = false;
    const { sent, calls } = open("/m/tok1", {
      ...guest,
      [LINK]: () => (used ? apiError(410, "MANAGE_LINK_EXPIRED", "x") : ok(managed)),
      [`${LINK}/availability`]: () => times(["stf_2"]),
      [`${LINK}/reschedule`]: () => {
        used = true;
        return ok({ ...managed, version: 2, appointment: { start: ELEVEN, end: "2026-06-09T08:45:00Z" }, new_manage_url: "https://schedora.test/m/tok2" });
      },
    });
    expect(await screen.findByText("Selam")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: messages.myBookings })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: messages.reschedule }));
    await pick();
    fireEvent.change(screen.getByLabelText("Staff"), { target: { value: "" } });
    await pick();
    confirm();
    expect(await screen.findByText(messages.useNewLink)).toBeInTheDocument();
    expect(screen.getByLabelText(messages.newLink)).toHaveValue("https://schedora.test/m/tok2");
    expect(window.location.pathname).toBe("/m/tok2");
    expect(screen.getByText(/11:00 AM to 11:45 AM EAT/)).toBeInTheDocument();
    expect(sent(`${LINK}/reschedule`)).toEqual([{ expected_version: 1, start: ELEVEN, staff_id: "stf_2" }]);
    expect(calls(`${LINK}/availability`).map(([u]) => new URL(String(u), "http://x").searchParams.get("staff"))).toEqual(["current", "any"]);
  });

  it("cancels, then shows the cancelled booking though the link is used up", async () => {
    const { sent, calls } = open("/m/tok1", {
      ...guest,
      [LINK]: () => ok(managed),
      [`${LINK}/cancellation-preview`]: () => ok({ late: false, consequence: "none", deposit_effect: money(0), cutoff_at: CUTOFF }),
      [`${LINK}/cancel`]: () => ok({ ...managed, version: 2, status: "cancelled" }),
    });
    fireEvent.click(await screen.findByRole("button", { name: messages.cancelBooking }));
    const dialog = await screen.findByRole("dialog", { name: messages.cancelBooking });
    expect(await within(dialog).findByText(messages.cancelOnTime)).toBeInTheDocument();
    expect(within(dialog).queryByLabelText(messages.reasonOptional)).not.toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: messages.cancelBooking }));
    expect(await screen.findByText("Cancelled")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: messages.cancelBooking })).not.toBeInTheDocument();
    expect(sent(`${LINK}/cancel`)).toEqual([{ expected_version: 1, acknowledge_consequence: false }]);
    fireEvent(window, new Event("focus"));
    expect(calls(LINK)).toHaveLength(1);
  });

  it("explains used and unknown links", async () => {
    open("/m/tok1", { ...guest, [LINK]: () => apiError(410, "MANAGE_LINK_EXPIRED", "x") });
    expect(await screen.findByRole("heading", { name: messages.linkExpired })).toBeInTheDocument();
    expect(screen.getByText(messages.linkExpiredHint).parentElement?.querySelector("a")).toHaveAttribute("href", "/sign-in?return_to=%2Fbookings");
  });

  it("says when a link is not valid, and leads a signed-in customer to their bookings", async () => {
    open("/m/nope/reschedule");
    expect(await screen.findByRole("heading", { name: messages.linkInvalid })).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: messages.myBookings })).toHaveAttribute("href", "/bookings");
  });

  it("lets a request only be cancelled", async () => {
    open("/m/tok1", { ...guest, [LINK]: () => ok({ ...managed, status: "pending" }) });
    expect(await screen.findByText(messages.requestsFixed)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: messages.reschedule })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: messages.cancelBooking })).toBeInTheDocument();
  });
});
