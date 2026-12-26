import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import { apiError, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import "../../test/pages";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));
afterEach(() => vi.unstubAllGlobals());

const money = (amount_minor: number) => ({ amount_minor, currency: "ETB" });
const request = (id: string, name: string, change: Record<string, unknown> = {}) => ({
  id,
  version: 1,
  status: "pending",
  awaiting_approval: true,
  provider: { id: "prv_1", slug: "selam", name: "Selam Salon", business_phone_e164: "+251911000111" },
  staff: { id: "stf_1", display_name: "Hana" },
  service: { id: "svc_1", name: "Haircut", sensitive: false },
  attendee: { id: "att_1", display_name: name },
  appointment: { start: "2026-06-02T07:00:00Z", end: "2026-06-02T07:45:00Z" },
  time_zone: "Africa/Addis_Ababa",
  snapshot: { price: money(50000), options: [], total: money(50000), deposit: money(15000), duration_minutes: 45 },
  payment_status: "not_required",
  expires_at: "2026-06-01T14:00:00Z",
  ...change,
});
const QUEUE = "/v1/providers/prv_1/booking-requests";
const act = (id: string, action: string) => `/v1/providers/prv_1/bookings/${id}/${action}`;

function open(role: string, handlers: Record<string, FetchHandler>) {
  const mock = stubFetch({
    "/v1/me": () => ok({ id: "usr_1", display_name: "Abebe", platform_role: "customer", identities: [] }),
    "/v1/me/memberships": () =>
      ok({ items: [{ id: "mbr_1", provider: { id: "prv_1", slug: "selam", name: "Selam Salon", status: "verified" }, role, staff_id: null }] }),
    ...handlers,
  });
  renderApp("/business/requests");
  return mock;
}

describe("requests (PRV-08, PRV-12)", () => {
  it("approves inline and takes the request off the list", async () => {
    let items = [request("bkg_1", "Selam"), request("bkg_2", "Dawit", { payment_status: "awaiting" })];
    open("receptionist", {
      [QUEUE]: () => ok({ items, next_cursor: null }),
      [act("bkg_1", "approve")]: () => {
        items = items.slice(1);
        return ok(request("bkg_1", "Selam", { version: 2, status: "confirmed" }));
      },
      [act("bkg_2", "approve")]: () => {
        items = [];
        return ok(request("bkg_2", "Dawit", { version: 2, awaiting_approval: false, payment_status: "awaiting" }));
      },
    });
    expect(await screen.findByText("Deposit of ETB 150 not paid yet")).toBeInTheDocument();
    expect(screen.getAllByText(/^Answer by Mon, 1 Jun/)).toHaveLength(2);
    fireEvent.click(screen.getByRole("button", { name: "Approve Selam, Haircut" }));
    expect(await screen.findByText(messages.approved)).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Selam")).not.toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Approve Dawit, Haircut" }));
    expect(await screen.findByText(messages.approvedDeposit)).toBeInTheDocument();
    expect(await screen.findByText(messages.noRequests)).toBeInTheDocument();
  });

  it("declines only with a reason", async () => {
    let items = [request("bkg_1", "Selam")];
    const mock = open("owner", {
      [QUEUE]: () => ok({ items, next_cursor: null }),
      [act("bkg_1", "decline")]: () => {
        items = [];
        return ok(request("bkg_1", "Selam", { version: 2, status: "declined" }));
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Decline Selam, Haircut" }));
    const dialog = await screen.findByRole("dialog", { name: messages.declineTitle });
    fireEvent.click(within(dialog).getByRole("button", { name: messages.decline }));
    expect(within(dialog).getByText("Required")).toBeInTheDocument();
    const sent = () => mock.mock.calls.filter(([url]) => String(url) === act("bkg_1", "decline"));
    expect(sent()).toHaveLength(0);
    fireEvent.change(within(dialog).getByLabelText(messages.declineReason), { target: { value: "Fully booked" } });
    fireEvent.click(within(dialog).getByRole("button", { name: messages.decline }));
    expect(await screen.findByText(messages.noRequests)).toBeInTheDocument();
    expect(JSON.parse(String(sent()[0]?.[1]?.body))).toEqual({ expected_version: 1, reason: "Fully booked" });
  });

  it("explains a request that lapsed and reloads the list", async () => {
    let items = [request("bkg_1", "Selam")];
    open("owner", {
      [QUEUE]: () => ok({ items, next_cursor: null }),
      [act("bkg_1", "approve")]: () => {
        items = [];
        return apiError(409, "INVALID_TRANSITION", "x");
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "Approve Selam, Haircut" }));
    expect(await screen.findByText(messages.alreadyChanged)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: messages.refresh }));
    expect(await screen.findByText(messages.noRequests)).toBeInTheDocument();
  });

  it("is hidden from the staff role", async () => {
    open("staff", {});
    expect(await screen.findByText(messages.notFound)).toBeInTheDocument();
  });
});
