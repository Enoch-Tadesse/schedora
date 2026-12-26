import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import { apiError, json, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import "../../test/pages";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));
afterEach(() => vi.unstubAllGlobals());

const money = (amount_minor: number) => ({ amount_minor, currency: "ETB" });
const BASE = "/v1/providers/prv_1";
const PAGE = "/business/calendar?date=2030-06-04";
const at = (hhmm: string) => new Date(`2030-06-04T${hhmm}:00+03:00`).toISOString();
const range = (from: string, to: string) => ({ start: at(from), end: at(to) });

const booking = (change: Record<string, unknown> = {}) => ({
  id: "bkg_1",
  version: 1,
  status: "confirmed",
  awaiting_approval: false,
  status_reason: null,
  provider: { id: "prv_1", slug: "selam", name: "Selam Salon", business_phone_e164: "+251911000111" },
  staff: { id: "stf_1", display_name: "Hana" },
  service: { id: "svc_1", name: "Haircut", sensitive: false },
  attendee: { id: "att_1", display_name: "Abebe" },
  appointment: range("10:00", "10:45"),
  time_zone: "Africa/Addis_Ababa",
  snapshot: { price: money(50000), options: [], total: money(50000), deposit: money(0), duration_minutes: 45 },
  payment_status: "not_required",
  expires_at: null,
  arrived_at: null,
  open_report: false,
  open_dispute: false,
  ...change,
});
const panel = (change: Record<string, unknown> = {}, b: Record<string, unknown> = {}) => ({
  booking: booking(b),
  attendee: { display_name: "Abebe", phone_e164: "+251911223344", phone_verified: false },
  attendee_kind: "walk_in",
  claimable: true,
  has_account: false,
  created_by_role: "receptionist",
  override_reason: null,
  grace_minutes: 15,
  history: [{ id: "bhs_1", action: "created", actor_role: "receptionist", actor_display_name: "Selam Salon", reason: null, before: null, after: {}, created_at: at("08:00") }],
  ...change,
});
const item = {
  id: "bkg_1",
  version: 1,
  status: "confirmed",
  staff_id: "stf_1",
  appointment: range("10:00", "10:45"),
  staff_blocked: range("10:00", "10:45"),
  service_name: "Haircut",
  attendee: { display_name: "Abebe", phone_e164: "+251911223344", phone_verified: false },
  payment_status: "not_required",
  open_report: false,
  reminder_undelivered: false,
  customer_unreachable: false,
  created_by_role: "receptionist",
  override_reason: "Wedding",
};
const staffRows = [
  { id: "stf_1", display_name: "Hana", membership_id: null, schedule_version: 1, service_ids: ["svc_1"] },
  { id: "stf_2", display_name: "Dawit", membership_id: null, schedule_version: 1, service_ids: [] },
];
const services = [
  { id: "svc_1", name: "Haircut", duration_minutes: 45, price: money(50000), options: [{ id: "opt_1", name: "Wash", extra_minutes: 15, extra_price: money(10000) }], eligible_staff_ids: ["stf_1"] },
  { id: "svc_2", name: "Braids", duration_minutes: 90, price: money(90000), options: [], eligible_staff_ids: ["stf_1", "stf_2"] },
];
const calendar = (items: unknown[] = [item]) => ({
  time_zone: "Africa/Addis_Ababa",
  staff: staffRows.map(({ id, display_name }) => ({ id, display_name })),
  items,
  time_off: [],
  working: [
    { staff_id: "stf_1", during: range("09:00", "12:00") },
    { staff_id: "stf_2", during: range("09:00", "12:00") },
  ],
  generated_at: at("08:00"),
});

function open(path: string, handlers: Record<string, FetchHandler> = {}, role = "receptionist") {
  const mock = stubFetch({
    "/v1/me": () => ok({ id: "usr_1", display_name: "Meron", phone_e164: null, platform_role: "customer", identities: [] }),
    "/v1/me/memberships": () =>
      ok({ items: [{ id: "mbr_1", provider: { id: "prv_1", slug: "selam", name: "Selam Salon", status: "verified" }, role, staff_id: role === "staff" ? "stf_1" : null }] }),
    [`${BASE}/calendar`]: () => ok(calendar()),
    [`${BASE}/staff`]: () => ok({ items: staffRows }),
    [`${BASE}/services`]: () => ok({ items: services }),
    [`${BASE}/booking-requests`]: () => ok({ items: [], next_cursor: null }),
    [`${BASE}/attendees`]: () => ok({ items: [] }),
    [`${BASE}/bookings/bkg_1`]: () => ok(panel()),
    ...handlers,
  });
  renderApp(path);
  const calls = (url: string) => mock.mock.calls.filter(([u]) => String(u).split("?")[0] === url);
  const sent = (url: string) => calls(url).map(([, init]) => JSON.parse(String(init?.body)) as Record<string, unknown>);
  return { calls, sent };
}

describe("calendar (PRV-04)", () => {
  it("shows bookings with flags and the free time around them", async () => {
    open(PAGE, { [`${BASE}/booking-requests`]: () => ok({ items: [{}, {}], next_cursor: null }) });
    const hana = await screen.findByRole("region", { name: "Hana" });
    expect(within(hana).getByRole("button", { name: /10:00 AM to 10:45 AM EAT.*Abebe.*Haircut.*After hours/ })).toBeInTheDocument();
    expect(within(hana).getAllByRole("button", { name: /^Free/ }).map((b) => b.textContent)).toEqual([
      expect.stringContaining("9:00 AM to 10:00 AM EAT"),
      expect.stringContaining("10:45 AM to 12:00 PM EAT"),
    ]);
    expect(await screen.findByRole("link", { name: "2 requests waiting" })).toHaveAttribute("href", "/business/requests");
  });

  it("keeps date, view and staff in the address", async () => {
    const { calls } = open(PAGE);
    await screen.findByRole("region", { name: "Hana" });
    fireEvent.click(screen.getByRole("button", { name: "Week" }));
    expect(await screen.findByRole("region", { name: "Tue, 4 Jun" })).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Staff"), { target: { value: "stf_2" } });
    fireEvent.click(screen.getByRole("button", { name: messages.nextWeek }));
    await waitFor(() => expect(window.location.search).toBe("?date=2030-06-11&view=week&staff=stf_2"));
    await waitFor(() =>
      expect(String(calls(`${BASE}/calendar`).at(-1)?.[0])).toBe(`${BASE}/calendar?from=2030-06-10&to=2030-06-16&staff_id=stf_2`),
    );
  });

  it("gives the staff role its own calendar and nothing to change", async () => {
    const { calls } = open(PAGE, { [`${BASE}/bookings/bkg_1`]: () => ok(panel({ claimable: false, attendee: { display_name: "Abebe", phone_e164: null, phone_verified: false } })) }, "staff");
    fireEvent.click(await screen.findByRole("button", { name: /Abebe/ }));
    const drawer = await screen.findByRole("dialog", { name: "Haircut" });
    expect(within(drawer).getAllByRole("button").map((b) => b.textContent)).toEqual([messages.close]);
    expect(within(drawer).queryByRole("link", { name: messages.call })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: messages.newBooking })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Free/ })).not.toBeInTheDocument();
    expect(calls(`${BASE}/booking-requests`)).toHaveLength(0);
  });

  it("says when a day has no bookings", async () => {
    open(PAGE, { [`${BASE}/calendar`]: () => ok(calendar([])) });
    expect(await screen.findByText(messages.noBookings)).toBeInTheDocument();
  });
});

describe("booking panel (PRV-05, PRV-13, PRV-07)", () => {
  it("opens from the address and cancels with a reason", async () => {
    let state = panel();
    const { sent } = open(`${PAGE}&booking=bkg_1`, {
      [`${BASE}/bookings/bkg_1`]: () => ok(state),
      [`${BASE}/bookings/bkg_1/cancel`]: () => {
        state = panel({ claimable: false }, { status: "cancelled", version: 2, status_reason: "Power cut" });
        return ok(state.booking);
      },
    });
    const drawer = await screen.findByRole("dialog", { name: "Haircut" });
    expect(await within(drawer).findByRole("link", { name: messages.call })).toHaveAttribute("href", "tel:+251911223344");
    expect(within(drawer).getByText(messages.bookedByDesk)).toBeInTheDocument();
    fireEvent.click(within(drawer).getByRole("button", { name: messages.cancelBooking }));
    const dialog = await screen.findByRole("dialog", { name: messages.cancelBooking });
    // Escape closes the dialog on top only.
    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => expect(dialog).not.toBeInTheDocument());
    expect(drawer).toBeInTheDocument();
    fireEvent.click(within(drawer).getByRole("button", { name: messages.cancelBooking }));
    const again = await screen.findByRole("dialog", { name: messages.cancelBooking });
    fireEvent.change(within(again).getByLabelText(messages.declineReason), { target: { value: "Power cut" } });
    fireEvent.click(within(again).getByRole("button", { name: messages.cancelBooking }));
    expect(await within(drawer).findByText("Cancelled")).toBeInTheDocument();
    expect(within(drawer).queryByRole("button", { name: messages.cancelBooking })).not.toBeInTheDocument();
    expect(sent(`${BASE}/bookings/bkg_1/cancel`)).toEqual([{ expected_version: 1, reason: "Power cut" }]);
    fireEvent.click(within(drawer).getByRole("button", { name: messages.close }));
    await waitFor(() => expect(window.location.search).toBe("?date=2030-06-04"));
  });

  it("approves a waiting request", async () => {
    let state = panel({ claimable: false }, { status: "pending", awaiting_approval: true });
    open(`${PAGE}&booking=bkg_1`, {
      [`${BASE}/bookings/bkg_1`]: () => ok(state),
      [`${BASE}/bookings/bkg_1/approve`]: () => {
        state = panel({ claimable: false }, { version: 2 });
        return ok(state.booking);
      },
    });
    const drawer = await screen.findByRole("dialog", { name: "Haircut" });
    fireEvent.click(await within(drawer).findByRole("button", { name: messages.approve }));
    expect(await within(drawer).findByText("Confirmed")).toBeInTheDocument();
    expect(within(drawer).queryByRole("button", { name: messages.approve })).not.toBeInTheDocument();
  });

  it("issues a claim code on opening and a new one on request", async () => {
    let n = 0;
    const url = `${BASE}/attendees/att_1/claim-codes`;
    const { calls } = open(`${PAGE}&booking=bkg_1`, {
      [url]: () => json(201, { success: true, data: { code: `00000${++n}`, expires_at: new Date(Date.now() + 600_000 - n).toISOString() } }),
    });
    fireEvent.click(await screen.findByRole("button", { name: messages.generateClaimCode }));
    const dialog = await screen.findByRole("dialog", { name: messages.claimCode });
    expect(await within(dialog).findByText("000001")).toBeInTheDocument();
    expect(within(dialog).getByText(/^Expires in (10:00|9:5\d)$/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: messages.newCode }));
    expect(await within(dialog).findByText("000002")).toBeInTheDocument();
    expect(calls(url)).toHaveLength(2);
  });
});

describe("new booking (PRV-06)", () => {
  const post = `${BASE}/bookings`;
  const created = (duplicate = false) => json(201, { success: true, data: { booking: booking(), duplicate_warning: duplicate } });
  const openFree = async () => {
    const hana = await screen.findByRole("region", { name: "Hana" });
    await waitFor(() => expect(screen.getByRole("button", { name: messages.newBooking })).toBeInTheDocument());
    const free = within(hana).getAllByRole("button", { name: /^Free/ })[0];
    if (!free) throw new Error("no free period");
    fireEvent.click(free);
    return screen.findByRole("dialog", { name: messages.newBooking });
  };

  it("books a free period with a name and a service", async () => {
    const { sent } = open(PAGE, { [post]: () => created() });
    const drawer = await openFree();
    const name = await within(drawer).findByLabelText("Name");
    expect(name).toHaveFocus();
    fireEvent.click(within(drawer).getByRole("button", { name: messages.save }));
    expect(within(drawer).getAllByText("Required")).toHaveLength(2);
    fireEvent.change(name, { target: { value: "Abebe" } });
    fireEvent.change(within(drawer).getByLabelText("Service"), { target: { value: "svc_1" } });
    expect(within(drawer).getByText("45 minutes, ETB 500")).toBeInTheDocument();
    fireEvent.click(within(drawer).getByLabelText("Wash"));
    expect(within(drawer).getByText("60 minutes, ETB 600")).toBeInTheDocument();
    fireEvent.click(within(drawer).getByRole("button", { name: messages.save }));
    expect(await screen.findByRole("dialog", { name: "Haircut" })).toBeInTheDocument();
    expect(sent(post)).toEqual([
      { attendee: { display_name: "Abebe" }, service_id: "svc_1", option_ids: ["opt_1"], staff_id: "stf_1", start: at("09:00") },
    ]);
  });

  it("books several services in one visit", async () => {
    const { sent } = open(PAGE, {
      [`${BASE}/services`]: () => ok({ items: services.map((s) => ({ ...s, eligible_staff_ids: ["stf_1"] })) }),
      [post]: () => created(),
    });
    const drawer = await openFree();
    fireEvent.change(await within(drawer).findByLabelText("Name"), { target: { value: "Abebe" } });
    fireEvent.change(within(drawer).getByLabelText("Service"), { target: { value: "svc_1" } });
    const more = within(drawer).getByRole("group", { name: messages.sameVisit });
    fireEvent.click(within(more).getByRole("checkbox"));
    fireEvent.click(within(drawer).getByRole("button", { name: messages.save }));
    await waitFor(() => expect(sent(post)).toHaveLength(1));
    expect(sent(post)[0]).toMatchObject({ service_id: "svc_1", added_service_ids: ["svc_2"] });
  });

  it("leaves room for the time a service needs before it", async () => {
    const { sent } = open(PAGE, {
      [`${BASE}/services`]: () => ok({ items: services.map((s) => ({ ...s, buffer_before_minutes: s.id === "svc_1" ? 10 : 0 })) }),
      [post]: () => created(),
    });
    const drawer = await openFree();
    fireEvent.change(await within(drawer).findByLabelText("Name"), { target: { value: "Abebe" } });
    const service = within(drawer).getByLabelText("Service");
    const time = within(drawer).getByLabelText("Time");
    expect(time).toHaveValue("09:00");
    fireEvent.change(service, { target: { value: "svc_1" } });
    expect(time).toHaveValue("09:10");
    fireEvent.change(service, { target: { value: "svc_2" } });
    expect(time).toHaveValue("09:00");
    // A time someone typed is theirs.
    fireEvent.change(time, { target: { value: "09:30" } });
    fireEvent.change(service, { target: { value: "svc_1" } });
    expect(time).toHaveValue("09:30");
    fireEvent.click(within(drawer).getByRole("button", { name: messages.save }));
    await waitFor(() => expect(sent(post)).toHaveLength(1));
    expect(sent(post)[0]).toMatchObject({ start: at("09:30") });
  });

  it("asks for a reason outside working hours and stays when the time is taken", async () => {
    const answers = [apiError(422, "OUTSIDE_WORKING_HOURS", "x"), apiError(409, "SLOT_UNAVAILABLE", "x"), created()];
    const { sent } = open(PAGE, { [post]: () => answers.shift() ?? created() });
    const drawer = await openFree();
    fireEvent.change(await within(drawer).findByLabelText("Name"), { target: { value: "Abebe" } });
    fireEvent.change(within(drawer).getByLabelText("Service"), { target: { value: "svc_1" } });
    fireEvent.change(within(drawer).getByLabelText("Time"), { target: { value: "20:30" } });
    const save = within(drawer).getByRole("button", { name: messages.save });
    fireEvent.click(save);
    expect(await within(drawer).findByText(messages.reasonForAfterHours)).toBeInTheDocument();
    fireEvent.click(save);
    expect(within(drawer).getByText("Required")).toBeInTheDocument();
    expect(sent(post)).toHaveLength(1);
    fireEvent.change(within(drawer).getByLabelText(messages.afterHoursReason), { target: { value: "Wedding" } });
    fireEvent.click(save);
    expect(await within(drawer).findByText(messages.timeTaken)).toBeInTheDocument();
    expect(sent(post)[1]).toMatchObject({ start: at("20:30"), override_reason: "Wedding" });
    // Another time is judged afresh, without the reason.
    fireEvent.change(within(drawer).getByLabelText("Time"), { target: { value: "11:00" } });
    expect(within(drawer).queryByLabelText(messages.afterHoursReason)).not.toBeInTheDocument();
    fireEvent.click(save);
    await waitFor(() => expect(sent(post)).toHaveLength(3));
    expect(sent(post)[2]).not.toHaveProperty("override_reason");
  });

  it("offers the person who already has the phone", async () => {
    const { sent } = open(PAGE, {
      [`${BASE}/attendees`]: () => ok({ items: [{ id: "att_9", kind: "walk_in", display_name: "Sara", phone_e164: "+251911223344", phone_verified: false }] }),
      [post]: () => created(),
    });
    const drawer = await openFree();
    fireEvent.change(await within(drawer).findByLabelText("Name"), { target: { value: "Sarah" } });
    fireEvent.change(within(drawer).getByLabelText("Phone (optional)"), { target: { value: "0911 22 33 44" } });
    expect(await within(drawer).findByText(messages.phoneExists)).toBeInTheDocument();
    fireEvent.click(within(drawer).getByRole("button", { name: "Book for Sara, +251911223344" }));
    expect(within(drawer).queryByLabelText("Name")).not.toBeInTheDocument();
    fireEvent.change(within(drawer).getByLabelText("Service"), { target: { value: "svc_2" } });
    fireEvent.click(within(drawer).getByRole("button", { name: messages.save }));
    await waitFor(() => expect(sent(post)).toHaveLength(1));
    expect(sent(post)[0]).toMatchObject({ attendee: { attendee_id: "att_9" }, service_id: "svc_2" });
  });

  it("shows a staff problem at its field", async () => {
    open(PAGE, { [post]: () => apiError(422, "STAFF_NOT_ELIGIBLE", "x") });
    const drawer = await openFree();
    fireEvent.change(await within(drawer).findByLabelText("Name"), { target: { value: "Abebe" } });
    fireEvent.change(within(drawer).getByLabelText("Service"), { target: { value: "svc_1" } });
    fireEvent.click(within(drawer).getByRole("button", { name: messages.save }));
    expect(await within(drawer).findByLabelText("Staff")).toHaveAccessibleDescription(messages.staffNotEligible);
  });

  it("asks before typed text is thrown away", async () => {
    open(PAGE);
    const drawer = await openFree();
    fireEvent.change(await within(drawer).findByLabelText("Name"), { target: { value: "Abebe" } });
    fireEvent.click(within(drawer).getByRole("button", { name: messages.cancel }));
    const ask = await screen.findByRole("dialog", { name: messages.discardBooking });
    fireEvent.click(within(ask).getByRole("button", { name: messages.keepEditing }));
    expect(within(drawer).getByLabelText("Name")).toHaveValue("Abebe");
    fireEvent.keyDown(window, { key: "Escape" });
    fireEvent.click(await screen.findByRole("button", { name: messages.discard }));
    await waitFor(() => expect(drawer).not.toBeInTheDocument());
  });
});

describe("calendar feed link (PRV-41)", () => {
  it("shows the link once and forgets it", async () => {
    open("/business/team/staff/stf_1", {
      [`${BASE}/members`]: () => ok({ items: [] }),
      [`${BASE}/staff/stf_1/ics-key`]: () => json(201, { success: true, data: { feed_url: "https://api.test/v1/staff/stf_1/calendar.ics?key=abc" } }),
    }, "owner");
    fireEvent.click(await screen.findByRole("button", { name: messages.getFeedLink }));
    const dialog = await screen.findByRole("dialog", { name: messages.feedLink });
    expect(within(dialog).getByText(messages.feedWarning)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: messages.createLink }));
    expect(await within(dialog).findByLabelText("Link")).toHaveValue("https://api.test/v1/staff/stf_1/calendar.ics?key=abc");
    fireEvent.click(within(dialog).getByRole("button", { name: messages.close }));
    fireEvent.click(screen.getByRole("button", { name: messages.getFeedLink }));
    expect(screen.queryByLabelText("Link")).not.toBeInTheDocument();
  });
});

describe("claim a walk-in profile (CUS-18)", () => {
  it("explains bad codes and overlaps, then claims", async () => {
    const answers = [
      apiError(404, "NOT_FOUND", "x"),
      json(409, { success: false, error: { code: "ATTENDEE_OVERLAP", message: "x", details: { booking_id: "bkg_7" } } }),
      ok({ id: "att_1", kind: "walk_in", display_name: "Abebe" }),
    ];
    const { sent } = open("/account", { "/v1/attendee-claims": () => answers.shift() ?? apiError(500, "INTERNAL", "x") });
    fireEvent.click(await screen.findByRole("button", { name: messages.claimProfile }));
    const dialog = await screen.findByRole("dialog", { name: messages.claimProfile });
    const claim = within(dialog).getByRole("button", { name: messages.claim });
    const code = within(dialog).getByLabelText("Code");
    fireEvent.change(code, { target: { value: "12 34" } });
    fireEvent.click(claim);
    expect(within(dialog).getByText("Enter the 6 digits")).toBeInTheDocument();
    fireEvent.change(code, { target: { value: "123456" } });
    fireEvent.click(claim);
    expect(await within(dialog).findByText(messages.codeInvalid)).toBeInTheDocument();
    fireEvent.click(claim);
    expect(await within(dialog).findByText(messages.claimOverlap)).toBeInTheDocument();
    expect(within(dialog).getByRole("link", { name: messages.viewThatBooking })).toHaveAttribute("href", "/bookings/bkg_7");
    fireEvent.click(claim);
    expect(await screen.findByText(messages.claimed)).toBeInTheDocument();
    expect(sent("/v1/attendee-claims")).toHaveLength(3);
  });
});

describe("rescheduling a booking (PRV-14)", () => {
  const MOVE = `${BASE}/bookings/bkg_1/reschedule`;
  async function openDrawer(handlers: Record<string, FetchHandler> = {}) {
    const app = open(PAGE, handlers);
    fireEvent.click(await screen.findByRole("button", { name: /Abebe/ }));
    const booked = await screen.findByRole("dialog", { name: "Haircut" });
    fireEvent.click(within(booked).getByRole("button", { name: messages.reschedule }));
    const drawer = await screen.findByRole("dialog", { name: messages.reschedule });
    return { ...app, drawer, move: () => fireEvent.click(within(drawer).getByRole("button", { name: messages.moveBooking })) };
  }

  it("needs a change and a reason, then moves the booking", async () => {
    const { drawer, move, sent } = await openDrawer({ [MOVE]: () => ok(booking({ version: 2 })) });
    expect(within(drawer).getByLabelText("Time")).toHaveValue("10:00");
    move();
    expect(within(drawer).getByText(messages.chooseChange)).toBeInTheDocument();
    expect(within(drawer).getByText("Required")).toBeInTheDocument();
    expect(sent(MOVE)).toHaveLength(0);
    fireEvent.change(within(drawer).getByLabelText("Time"), { target: { value: "11:00" } });
    fireEvent.change(within(drawer).getByLabelText(messages.declineReason), { target: { value: " Hana is ill " } });
    move();
    expect(await screen.findByText(messages.bookingMoved)).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: messages.reschedule })).not.toBeInTheDocument();
    expect(sent(MOVE)).toEqual([{ expected_version: 1, start: at("11:00"), reason: "Hana is ill" }]);
  });

  it("asks why the booking moves outside working hours", async () => {
    let answers = 0;
    const { drawer, move, sent } = await openDrawer({
      [MOVE]: () => (answers++ === 0 ? apiError(422, "OUTSIDE_WORKING_HOURS", "x") : ok(booking({ version: 2 }))),
    });
    fireEvent.change(within(drawer).getByLabelText("Time"), { target: { value: "21:00" } });
    fireEvent.change(within(drawer).getByLabelText(messages.declineReason), { target: { value: "Power cut" } });
    move();
    expect(await within(drawer).findByText(messages.reasonForAfterHours)).toBeInTheDocument();
    fireEvent.change(within(drawer).getByLabelText(messages.afterHoursReason), { target: { value: "Owner agreed" } });
    move();
    await waitFor(() => expect(sent(MOVE)).toHaveLength(2));
    expect(sent(MOVE)[1]).toMatchObject({ start: at("21:00"), override_reason: "Owner agreed" });
  });
});
