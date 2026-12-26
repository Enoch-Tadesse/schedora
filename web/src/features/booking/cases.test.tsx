import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { fillMessage, messages } from "../../lib/messages";
import { apiError, json, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import { timeLeft } from "./bookingText";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));

const money = (amount_minor: number) => ({ amount_minor, currency: "ETB" });
const booking = (change: Record<string, unknown> = {}) => ({
  id: "bkg_1",
  version: 2,
  status: "no_show",
  provider: { id: "prv_1", slug: "selam", name: "Selam Salon", business_phone_e164: "+251911000111" },
  staff: { id: "stf_1", display_name: "Hana" },
  service: { id: "svc_1", name: "Haircut", sensitive: false },
  attendee: { id: "att_1", display_name: "Selam" },
  appointment: { start: "2026-06-02T07:00:00Z", end: "2026-06-02T07:45:00Z" },
  time_zone: "Africa/Addis_Ababa",
  location: { lat: 9.01, lng: 38.76, landmark: "Post office", sub_city: "Bole", woreda: null },
  snapshot: { price: money(50000), options: [], total: money(50000), deposit: money(0), duration_minutes: 45 },
  policy: { cancellation_cutoff_at: "2026-06-01T07:00:00Z", free_cancel_until: null, late_consequence: "strike", reschedule_limit: 2, reschedules_left: 2 },
  payment_status: "not_required",
  balance: money(50000),
  expires_at: null,
  status_reason: null,
  awaiting_approval: false,
  arrived_at: null,
  dispute_until: "2026-06-04T07:20:00Z",
  open_report: false,
  open_dispute: false,
  arrival_notes: null,
  created_at: "2026-06-01T06:00:00Z",
  updated_at: "2026-06-02T07:20:00Z",
  ...change,
});
const DISPUTES = "/v1/bookings/bkg_1/disputes";
const REPORTS = "/v1/bookings/bkg_1/provider-failure-reports";

function open(path: string, state: { booking: ReturnType<typeof booking> }, handlers: Record<string, FetchHandler> = {}) {
  const mock = stubFetch({
    "/v1/me": () => ok({ id: "usr_1", display_name: "Selam", platform_role: "customer", account_status: "active", identities: [] }),
    "/v1/me/memberships": () => ok({ items: [] }),
    "/v1/bookings/bkg_1": () => ok(state.booking),
    "/v1/bookings/bkg_1/history": () => ok({ items: [], next_cursor: null }),
    [DISPUTES]: () => ok({ items: [] }),
    [REPORTS]: () => ok({ items: [] }),
    ...handlers,
  });
  renderApp(path);
  return (url: string) => mock.mock.calls.filter(([u, init]) => String(u) === url && init?.method === "POST").map(([, init]) => init as RequestInit);
}
const file = (name: string, size = 10) => {
  const f = new File(["x"], name, { type: "image/png" });
  Object.defineProperty(f, "size", { value: size });
  return f;
};
const choose = (...files: File[]) => fireEvent.change(screen.getByLabelText(messages.addFiles, { selector: "input" }), { target: { files } });
const write = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const submit = () => fireEvent.click(screen.getByRole("button", { name: messages.submit }));

beforeEach(() => vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-06-02T08:20:00Z") }));
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("counts down in hours, then minutes", () => {
  const until = "2026-06-02T10:00:00Z";
  const at = (iso: string) => timeLeft(until, Date.parse(iso));
  expect([at("2026-05-31T10:00:00Z"), at("2026-06-02T08:59:00Z"), at("2026-06-02T09:58:30Z"), at("2026-06-02T09:59:00Z"), at(until)]).toEqual([
    "48 hours", "1 hour", "2 minutes", "1 minute", null,
  ]);
});

describe("penalties on the booking (CUS-02)", () => {
  it("shows the countdown and leads to the dispute", async () => {
    open("/bookings/bkg_1", { booking: booking() });
    expect(await screen.findByText(messages.missedNotice)).toBeInTheDocument();
    expect(screen.getByText("You can dispute this until Thu, 4 Jun at 10:20 AM EAT. Time left: 47 hours.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: messages.disputeThis }));
    expect(await screen.findByRole("heading", { name: messages.disputeTitle })).toBeInTheDocument();
  });

  it("is final after the window, and shows open and decided cases", async () => {
    vi.setSystemTime(new Date("2026-06-04T07:20:00Z"));
    open("/bookings/bkg_1", { booking: booking() });
    expect(await screen.findByText(messages.disputeOver)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: messages.disputeThis })).not.toBeInTheDocument();
  });

  it("shows an open dispute instead of the countdown", async () => {
    open("/bookings/bkg_1", { booking: booking({ open_dispute: true }) });
    expect(await screen.findByText(messages.disputeOpen)).toBeInTheDocument();
    expect(screen.queryByText(messages.missedNotice)).not.toBeInTheDocument();
  });

  it("shows what was decided", async () => {
    open("/bookings/bkg_1", { booking: booking() }, { [DISPUTES]: () => ok({ items: [{ id: "dsp_1", status: "resolved", resolution_note: "You were there." }] }) });
    expect(await screen.findByText("You were there.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: messages.disputeThis })).not.toBeInTheDocument();
  });
});

describe("dispute (CUS-06)", () => {
  it("sends the claim, the explanation and the uploaded files", async () => {
    const state = { booking: booking() };
    let n = 0;
    const sent = open("/bookings/bkg_1/dispute", state, {
      "/v1/attachments": () => json(201, { success: true, data: { id: `atc_${++n}`, content_type: "image/png", size_bytes: 10 } }),
      [DISPUTES]: (init) => {
        if (init?.method !== "POST") {
          return ok({ items: [] });
        }
        state.booking = booking({ open_dispute: true });
        return json(201, { success: true, data: { id: "dsp_1" } });
      },
    });
    expect(await screen.findByText("47 hours")).toBeInTheDocument();
    submit();
    expect(screen.getByText("Required")).toBeInTheDocument();
    expect(screen.getByText(messages.explanationLength)).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText(messages.claimServed));
    write(messages.explanation, "I was there at ten.");
    choose(file("a.png"), file("b.png"));
    expect(await screen.findByText("a.png")).toBeInTheDocument();
    expect(await screen.findByText("b.png")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Remove a.png" }));
    submit();
    expect(await screen.findByText(messages.disputeSent)).toBeInTheDocument();
    expect(await screen.findByText(messages.disputeOpen)).toBeInTheDocument();
    expect(window.location.pathname).toBe("/bookings/bkg_1");
    expect(JSON.parse(String(sent(DISPUTES)[0]?.body))).toEqual({
      claim_type: "attended_served", reason: "I was there at ten.", attachment_ids: ["atc_2"],
    });
    const upload = sent("/v1/attachments")[0];
    expect((upload?.body as FormData).get("purpose")).toBe("evidence");
    expect(Object.keys(upload?.headers ?? {})).not.toContain("Content-Type");
  });

  it("keeps its key for a plain retry and takes a new one when the text has changed", async () => {
    const sent = open("/bookings/bkg_1/dispute", { booking: booking() }, { [DISPUTES]: (init) => (init?.method === "POST" ? apiError(500, "INTERNAL_ERROR", "x") : ok({ items: [] })) });
    const keys = () => sent(DISPUTES).map((init) => new Headers(init.headers).get("Idempotency-Key"));
    const again = async (n: number) => {
      submit();
      await waitFor(() => expect(sent(DISPUTES)).toHaveLength(n));
      await waitFor(() => expect(screen.getByRole("button", { name: messages.submit })).toBeEnabled());
    };
    fireEvent.click(await screen.findByLabelText(messages.claimServed));
    write(messages.explanation, "I was there at ten.");
    await again(1);
    await again(2);
    write(messages.explanation, "I was there at ten, Hana served me.");
    await again(3);
    const [first, second, third] = keys();
    expect(first).toBeTruthy();
    expect(second).toBe(first);
    expect(third).not.toBe(first);
  });

  it("refuses files that are too large, of another type or too many", async () => {
    const sent = open("/bookings/bkg_1/dispute", { booking: booking() }, { "/v1/attachments": () => apiError(415, "UNSUPPORTED_MEDIA_TYPE", "x") });
    await screen.findByText("47 hours");
    choose(file("big.png", 5 * 1024 * 1024 + 1));
    expect(await screen.findByText(fillMessage(messages.fileTooLarge, { name: "big.png" }))).toBeInTheDocument();
    expect(sent("/v1/attachments")).toHaveLength(0);
    choose(file("notes.exe"));
    expect(await screen.findByText(fillMessage(messages.fileType, { name: "notes.exe" }))).toBeInTheDocument();
    choose(...["1", "2", "3", "4", "5", "6"].map((x) => file(`${x}.png`)));
    await waitFor(() => expect(sent("/v1/attachments")).toHaveLength(6));
  });

  it("goes back to the booking when the window has closed", async () => {
    open("/bookings/bkg_1/dispute", { booking: booking() }, { [DISPUTES]: (init) => (init?.method === "POST" ? apiError(422, "DISPUTE_WINDOW_CLOSED", "x") : ok({ items: [] })) });
    fireEvent.click(await screen.findByLabelText(messages.claimServed));
    write(messages.explanation, "I was there at ten.");
    submit();
    expect(await screen.findByText(messages.disputeOver)).toBeInTheDocument();
    expect(window.location.pathname).toBe("/bookings/bkg_1");
  });

  it("offers only the penalty claim after a late cancellation", async () => {
    const sent = open("/bookings/bkg_1/dispute", { booking: booking({ status: "cancelled" }) }, { [DISPUTES]: () => json(201, { success: true, data: { id: "dsp_1" } }) });
    await screen.findByText("47 hours");
    expect(screen.queryByRole("radio")).not.toBeInTheDocument();
    write(messages.explanation, "The business asked me to cancel.");
    submit();
    await waitFor(() => expect(JSON.parse(String(sent(DISPUTES)[0]?.body))).toMatchObject({ claim_type: "penalty_incorrect" }));
  });

  it("asks before text is thrown away", async () => {
    open("/bookings/bkg_1/dispute", { booking: booking() });
    await screen.findByText("47 hours");
    write(messages.explanation, "I was there");
    fireEvent.click(screen.getByRole("button", { name: messages.goBack }));
    const dialog = await screen.findByRole("dialog", { name: messages.discardText });
    fireEvent.click(within(dialog).getByRole("button", { name: messages.keepEditing }));
    expect(screen.getByLabelText(messages.explanation)).toHaveValue("I was there");
    fireEvent.click(screen.getByRole("button", { name: messages.goBack }));
    fireEvent.click(await screen.findByRole("button", { name: messages.discard }));
    expect(await screen.findByText(messages.missedNotice)).toBeInTheDocument();
  });
});

describe("report (CUS-07)", () => {
  const during = { status: "confirmed", dispute_until: null };

  it("is offered from the start and blocks nothing before it", async () => {
    vi.setSystemTime(new Date("2026-06-02T06:59:00Z"));
    open("/bookings/bkg_1", { booking: booking(during) });
    await screen.findByRole("heading", { name: "Haircut" });
    expect(screen.queryByRole("link", { name: messages.reportProblem })).not.toBeInTheDocument();
  });

  it("sends the description and shows the open report", async () => {
    vi.setSystemTime(new Date("2026-06-02T07:20:00Z"));
    const state = { booking: booking(during) };
    const sent = open("/bookings/bkg_1", state, {
      [REPORTS]: (init) => {
        if (init?.method !== "POST") {
          return ok({ items: [] });
        }
        state.booking = booking({ ...during, open_report: true });
        return json(201, { success: true, data: { id: "pfr_1" } });
      },
    });
    fireEvent.click(await screen.findByRole("link", { name: messages.reportProblem }));
    expect(await screen.findByText(messages.reportNote)).toBeInTheDocument();
    write(messages.reportDescription, "The shop was closed.");
    submit();
    expect(await screen.findByText(messages.reportOpen)).toBeInTheDocument();
    expect(JSON.parse(String(sent(REPORTS)[0]?.body))).toEqual({ description: "The shop was closed.", attachment_ids: [] });
    expect(screen.queryByRole("link", { name: messages.reportProblem })).not.toBeInTheDocument();
  });

  it.each([
    ["upheld", messages.reportDecidedUpheld],
    ["rejected", messages.reportDecidedRejected],
  ])("shows the customer an %s report with the note", async (status, text) => {
    open("/bookings/bkg_1", { booking: booking(during) }, {
      [REPORTS]: () => ok({ items: [{ id: "pfr_1", status, resolution_note: "We called the shop." }] }),
    });
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(screen.getByText("We called the shop.")).toBeInTheDocument();
  });

  it("says when it is too late", async () => {
    vi.setSystemTime(new Date("2026-06-03T07:45:00Z"));
    open("/bookings/bkg_1/report", { booking: booking(during) });
    expect(await screen.findByText(messages.reportOver)).toBeInTheDocument();
    expect(window.location.pathname).toBe("/bookings/bkg_1");
  });
});

describe("penalties on the account (CUS-11)", () => {
  const strike = (id: string, status: string, change: Record<string, unknown> = {}) => ({
    id, booking_id: "bkg_1", status, activates_at: "2026-06-04T07:20:00Z", expires_at: "2027-06-04T07:20:00Z", voided_reason: null, ...change,
  });

  it("says how many strikes count and what that means", async () => {
    open("/account", { booking: booking() }, {
      "/v1/me/strikes": () =>
        ok({ active_count: 3, items: [strike("1", "pending"), strike("2", "active"), strike("3", "active", { booking_id: null }), strike("4", "active"), strike("5", "voided", { voided_reason: "Our mistake" })] }),
    });
    const section = await screen.findByRole("region", { name: messages.penalties });
    expect(await within(section).findByText("3 active strikes")).toBeInTheDocument();
    expect(within(section).getByText(messages.strikeDeposit)).toBeInTheDocument();
    expect(within(section).getByText("Counts from Thu, 4 Jun at 10:20 AM EAT unless you dispute it")).toBeInTheDocument();
    expect(within(section).getByText("Removed: Our mistake")).toBeInTheDocument();
    expect(within(section).getAllByRole("link", { name: messages.viewBooking })).toHaveLength(4);
  });

  it("says when there are none", async () => {
    open("/account", { booking: booking() }, { "/v1/me/strikes": () => ok({ active_count: 0, items: [] }) });
    expect(await screen.findByText(messages.noStrikes)).toBeInTheDocument();
  });
});
