import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import { apiError, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import "../../test/pages";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));

const BASE = "/v1/providers/prv_1";
const BOOKING = `${BASE}/bookings/bkg_1`;
const money = (amount_minor: number) => ({ amount_minor, currency: "ETB" });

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
  appointment: { start: "2026-06-02T07:00:00Z", end: "2026-06-02T07:45:00Z" },
  time_zone: "Africa/Addis_Ababa",
  snapshot: { price: money(50000), options: [], total: money(50000), deposit: money(0), duration_minutes: 45 },
  payment_status: "not_required",
  expires_at: null,
  arrived_at: null,
  open_report: false,
  open_dispute: false,
  ...change,
});

function open(state: { booking: ReturnType<typeof booking> }, handlers: Record<string, FetchHandler> = {}, role = "staff") {
  const mock = stubFetch({
    "/v1/me": () => ok({ id: "usr_1", display_name: "Hana", platform_role: "customer", identities: [] }),
    "/v1/me/memberships": () =>
      ok({ items: [{ id: "mbr_1", provider: { id: "prv_1", slug: "selam", name: "Selam Salon", status: "verified" }, role, staff_id: "stf_1" }] }),
    [`${BASE}/calendar`]: () =>
      ok({ time_zone: "Africa/Addis_Ababa", staff: [{ id: "stf_1", display_name: "Hana" }], items: [], time_off: [], working: [] }),
    [BOOKING]: () =>
      ok({
        booking: state.booking,
        attendee: { display_name: "Abebe", phone_e164: null, phone_verified: false },
        attendee_kind: "self",
        claimable: false,
        has_account: true,
        created_by_role: "customer",
        override_reason: null,
        grace_minutes: 15,
        history: [],
      }),
    ...handlers,
  });
  renderApp("/business/calendar?date=2026-06-02&booking=bkg_1");
  const sent = (action: string) =>
    mock.mock.calls.filter(([url]) => String(url) === `${BOOKING}/${action}`).map(([, init]) => JSON.parse(String(init?.body)));
  return { sent, drawer: () => screen.findByRole("dialog", { name: "Haircut" }) };
}

beforeEach(() => vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-06-02T07:20:00Z") }));
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("day actions in the booking panel (PRV-05)", () => {
  it("lets staff record an arrival and then complete", async () => {
    const state = { booking: booking() };
    const { sent, drawer } = open(state, {
      [`${BOOKING}/arrival`]: () => ok((state.booking = booking({ version: 2, arrived_at: "2026-06-02T07:20:00Z" }))),
      [`${BOOKING}/complete`]: () => ok((state.booking = booking({ version: 3, status: "completed" }))),
    });
    fireEvent.click(await within(await drawer()).findByRole("button", { name: messages.arrived }));
    expect(await screen.findByText(messages.arrivalRecorded)).toBeInTheDocument();
    expect(await within(await drawer()).findByText("10:20 AM EAT")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: messages.arrived })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: messages.complete }));
    await waitFor(() => expect(sent("complete")).toEqual([{ expected_version: 2 }]));
    await waitFor(() => expect(screen.queryByRole("button", { name: messages.noShow })).not.toBeInTheDocument());
    expect(sent("arrival")).toEqual([{ expected_version: 1 }]);
  });

  it("marks a no-show only with a reason, and says what happens (PRV-16)", async () => {
    const state = { booking: booking({ payment_status: "paid" }) };
    const { sent, drawer } = open(state, {
      [`${BOOKING}/no-show`]: () => ok((state.booking = booking({ version: 2, status: "no_show" }))),
    });
    fireEvent.click(await within(await drawer()).findByRole("button", { name: messages.noShow }));
    const dialog = await screen.findByRole("dialog", { name: messages.markMissed });
    expect(within(dialog).getByText(`${messages.missedStrike} ${messages.missedDeposit}`)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: messages.markMissed }));
    expect(within(dialog).getByText("Required")).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText(messages.declineReason), { target: { value: "Did not come" } });
    fireEvent.click(within(dialog).getByRole("button", { name: messages.markMissed }));
    expect(await screen.findByText(messages.markedMissed)).toBeInTheDocument();
    expect(sent("no-show")).toEqual([{ expected_version: 1, reason: "Did not come" }]);
  });

  it("explains a report that arrived in the meantime", async () => {
    const { drawer } = open({ booking: booking() }, { [`${BOOKING}/no-show`]: () => apiError(409, "REPORT_OPEN", "x") });
    fireEvent.click(await within(await drawer()).findByRole("button", { name: messages.noShow }));
    const dialog = await screen.findByRole("dialog", { name: messages.markMissed });
    fireEvent.change(within(dialog).getByLabelText(messages.declineReason), { target: { value: "Did not come" } });
    fireEvent.click(within(dialog).getByRole("button", { name: messages.markMissed }));
    expect(await within(dialog).findByText(messages.reportOpenDesk)).toBeInTheDocument();
  });

  it("offers no no-show while a report is open", async () => {
    const { drawer } = open({ booking: booking({ open_report: true }) }, {}, "owner");
    const panel = await drawer();
    expect(await within(panel).findByText(messages.reportOpenDesk)).toBeInTheDocument();
    expect(within(panel).queryByRole("button", { name: messages.noShow })).not.toBeInTheDocument();
  });

  it("shortens a late service within its bounds (PRV-15)", async () => {
    const state = { booking: booking({ version: 2, arrived_at: "2026-06-02T07:18:00Z" }) };
    const { sent, drawer } = open(state, { [`${BOOKING}/late-outcome`]: () => ok((state.booking = booking({ version: 3 }))) });
    fireEvent.click(await within(await drawer()).findByRole("button", { name: messages.lateOutcome }));
    const dialog = await screen.findByRole("dialog", { name: messages.lateOutcome });
    expect(within(dialog).getByText("10:18 AM EAT")).toBeInTheDocument();
    const time = within(dialog).getByLabelText(messages.newEnd);
    const save = within(dialog).getByRole("button", { name: messages.save });
    fireEvent.change(within(dialog).getByLabelText(messages.declineReason), { target: { value: "Late" } });
    for (const wrong of ["10:24", "10:46", "09:59"]) {
      fireEvent.change(time, { target: { value: wrong } });
      fireEvent.click(save);
      expect(time).toHaveAttribute("aria-invalid", "true");
    }
    fireEvent.change(time, { target: { value: "10:30" } });
    fireEvent.click(save);
    expect(await screen.findByText(messages.shortened)).toBeInTheDocument();
    expect(sent("late-outcome")).toEqual([
      { expected_version: 2, outcome: "shortened", reason: "Late", new_end: "2026-06-02T07:30:00.000Z" },
    ]);
  });

  it("can mark a late customer as missed instead", async () => {
    const state = { booking: booking({ version: 2, arrived_at: "2026-06-02T07:18:00Z" }) };
    const { sent, drawer } = open(state, {
      [`${BOOKING}/late-outcome`]: () => ok((state.booking = booking({ version: 3, status: "no_show" }))),
    });
    fireEvent.click(await within(await drawer()).findByRole("button", { name: messages.lateOutcome }));
    const dialog = await screen.findByRole("dialog", { name: messages.lateOutcome });
    fireEvent.click(within(dialog).getByRole("radio", { name: new RegExp(messages.markMissed) }));
    fireEvent.change(within(dialog).getByLabelText(messages.declineReason), { target: { value: "Too late" } });
    fireEvent.click(within(dialog).getByRole("button", { name: messages.markMissed }));
    expect(await screen.findByText(messages.markedMissed)).toBeInTheDocument();
    expect(sent("late-outcome")).toEqual([{ expected_version: 2, outcome: "no_show", reason: "Too late" }]);
  });
});
