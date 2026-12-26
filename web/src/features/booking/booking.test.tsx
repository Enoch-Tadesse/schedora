import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { WRITE_TIMEOUT_MS } from "../../lib/api";
import { messages } from "../../lib/messages";
import { apiError, json, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import { clearAttempt } from "./attempt";

const money = (amount_minor: number) => ({ amount_minor, currency: "ETB" });
const NINE = "2026-06-02T06:00:00Z"; // 9:00 AM in Addis Ababa
const TEN = "2026-06-02T07:00:00Z";

const page = {
  id: "prv_1",
  slug: "bole-hair",
  name: "Bole Hair Studio",
  category: "salon",
  description: "Cuts and colour",
  business_phone_e164: "+251911000111",
  location: { lat: 9.01, lng: 38.76 },
  landmark: "Next to the Bole post office",
  sub_city: "Bole",
  woreda: null,
  time_zone: "Africa/Addis_Ababa",
  booking_mode: "instant",
  payment_instructions: null as string | null,
  rating_average: null,
  review_count: 0,
  accepting_bookings: true,
  services: [
    {
      id: "svc_1",
      name: "Haircut",
      description: null,
      duration_minutes: 45,
      price: money(50000),
      deposit: { type: "none", value: 0 },
      options: [{ id: "opt_1", name: "Wash", extra_minutes: 15, extra_price: money(10000) }],
      eligible_staff_ids: ["stf_1"],
    },
    {
      id: "svc_2",
      name: "Shave",
      description: null,
      duration_minutes: 20,
      price: money(20000),
      deposit: { type: "none", value: 0 },
      options: [],
      eligible_staff_ids: ["stf_1", "stf_2"],
    },
  ],
  staff: [
    { id: "stf_1", display_name: "Hana" },
    { id: "stf_2", display_name: "Dawit" },
  ],
};

const user = {
  id: "usr_1",
  display_name: "Selam",
  phone_e164: null,
  phone_verified: false,
  account_status: "active",
  platform_role: "none",
  mfa_enrolled: false,
  identities: [],
};

const attendee = {
  id: "att_1",
  kind: "self",
  display_name: "Selam",
  relationship: null,
  phone_e164: null,
  phone_verified: false,
  guardians: [],
  created_at: "2026-05-01T00:00:00Z",
};

const quote = {
  policy_version_id: "pol_1",
  price: money(50000),
  options_total: money(0),
  total: money(50000),
  deposit: money(0),
  balance: money(50000),
  appointment: { start: TEN, end: "2026-06-02T07:45:00Z" },
  staff_blocked: { start: TEN, end: "2026-06-02T07:45:00Z" },
  cancellation: { cutoff_at: "2026-06-01T07:00:00Z", late_consequence: "strike" },
  reschedule_limit: 2,
  booking_mode: "instant",
};

const booking = {
  id: "bkg_1",
  version: 1,
  status: "confirmed",
  provider: { id: "prv_1", slug: "bole-hair", name: page.name, business_phone_e164: page.business_phone_e164 },
  staff: { id: "stf_1", display_name: "Hana" },
  service: { id: "svc_1", name: "Haircut", sensitive: false },
  attendee: { id: "att_1", display_name: "Selam" },
  appointment: { start: TEN, end: "2026-06-02T07:45:00Z" },
  time_zone: page.time_zone,
  location: { lat: 9.01, lng: 38.76, landmark: page.landmark, sub_city: "Bole", woreda: null },
  snapshot: { price: money(50000), options: [], total: money(50000), deposit: money(0), duration_minutes: 45 },
  policy: { cancellation_cutoff_at: "2026-06-01T07:00:00Z", late_consequence: "strike", reschedule_limit: 2, reschedules_left: 2 },
  payment_status: "not_required",
  balance: money(50000),
  expires_at: null as string | null,
  status_reason: null,
  awaiting_approval: false,
  open_report: false,
  open_dispute: false,
  arrived_at: null,
  dispute_until: null,
  arrival_notes: "Ring the bell",
  created_at: "2026-06-01T06:00:00Z",
  updated_at: "2026-06-01T06:00:00Z",
};

const slot = (start: string) => ({ start, end: start, staff_ids: ["stf_1"] });
const availability = (starts: string[]) => ({
  time_zone: page.time_zone,
  days: [
    { local_date: "2026-06-01", slots: [] },
    { local_date: "2026-06-02", slots: starts.map(slot) },
  ],
});

const REVIEW = `/p/bole-hair/book?step=review&service=svc_1&start=${encodeURIComponent(TEN)}`;

function stub(handlers: Record<string, FetchHandler> = {}) {
  return stubFetch({
    "/v1/me": () => ok(user),
    "/v1/public/providers/bole-hair": () => ok(page),
    "/v1/public/providers/bole-hair/reviews": () => ok({ items: [], next_cursor: null }),
    "/v1/providers/prv_1/availability": () => ok(availability([NINE, TEN])),
    "/v1/me/attendees": () => ok({ items: [attendee] }),
    "/v1/quotes": () => ok(quote),
    "/v1/bookings": () => json(201, { success: true, data: booking }),
    "/v1/bookings/bkg_1": () => ok(booking),
    "/v1/bookings/bkg_1/history": () =>
      ok({
        items: [
          {
            id: "hst_1",
            action: "created",
            actor_role: "customer",
            actor_display_name: "Selam",
            reason: null,
            before: null,
            after: {},
            created_at: "2026-06-01T06:00:00Z",
          },
        ],
        next_cursor: null,
      }),
    ...handlers,
  });
}

type FetchMock = ReturnType<typeof stubFetch>;
const posts = (mock: FetchMock, path: string) =>
  mock.mock.calls.filter(([url, init]) => String(url) === path && init?.method === "POST").map(([, init]) => init as RequestInit);
const keyOf = (init: RequestInit | undefined) => (init?.headers as Record<string, string>)["Idempotency-Key"];
const address = () => window.location.pathname + window.location.search;
const confirmButton = () => screen.findByRole("button", { name: "Confirm booking" });

async function pressConfirm() {
  const button = await confirmButton();
  await waitFor(() => expect(button).toBeEnabled());
  fireEvent.click(button);
  return button;
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2026-06-01T06:00:00Z") });
  clearAttempt();
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("provider page (PUB-05, PUB-06)", () => {
  it("lists services with a way to book, and skips the options step when there are none", async () => {
    stub();
    renderApp("/p/bole-hair");
    expect(await screen.findByRole("heading", { name: page.name })).toBeInTheDocument();
    expect(screen.getByText("45 min, ETB 500")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Book Haircut" })).toHaveAttribute("href", "/p/bole-hair/book?step=service&service=svc_1");
    expect(screen.getByRole("link", { name: "Book Shave" })).toHaveAttribute("href", "/p/bole-hair/book?step=time&service=svc_2");
    expect(screen.getByRole("link", { name: /^Call/ })).toHaveAttribute("href", "tel:+251911000111");
  });

  it("offers no booking while the business is suspended", async () => {
    stub({ "/v1/public/providers/bole-hair": () => ok({ ...page, accepting_bookings: false }) });
    renderApp("/p/bole-hair");
    expect(await screen.findByText(messages.notTakingBookings)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /^Book/ })).not.toBeInTheDocument();
  });

  it("answers an unknown business with the not found page", async () => {
    stub();
    renderApp("/p/nobody");
    expect(await screen.findByText(messages.notFound)).toBeInTheDocument();
  });

  it("opens reviews over the page and closes back to it", async () => {
    stub();
    renderApp("/p/bole-hair/reviews");
    const drawer = await screen.findByRole("dialog", { name: "Reviews" });
    expect(await within(drawer).findByText(messages.noReviews)).toBeInTheDocument();
    fireEvent.click(within(drawer).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(address()).toBe("/p/bole-hair"));
  });
});

describe("booking flow (BKG-01 to BKG-04)", () => {
  it("walks from the business to a confirmed booking, and Back leads to the business", async () => {
    const mock = stub();
    renderApp("/p/bole-hair");
    fireEvent.click(await screen.findByRole("link", { name: "Book Haircut" }));

    fireEvent.click(await screen.findByRole("checkbox", { name: /Wash/ }));
    await waitFor(() => expect(screen.getByText("ETB 600")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));

    await screen.findByRole("button", { name: "10:00 AM EAT" });
    // Back keeps the earlier choices (UFS §2.6).
    act(() => window.history.back());
    expect(await screen.findByRole("checkbox", { name: /Wash/ })).toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
    fireEvent.click(await screen.findByRole("button", { name: "10:00 AM EAT" }));
    expect(screen.getByRole("heading", { name: "Choose a time" })).toHaveFocus();
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));

    await screen.findByText("You can reschedule 2 times.");
    expect(screen.getByText(/Free cancellation until Mon, 1 Jun at 10:00 AM EAT/)).toBeInTheDocument();
    await pressConfirm();

    expect(await screen.findByRole("heading", { name: "Booking confirmed" })).toBeInTheDocument();
    expect(address()).toBe("/bookings/bkg_1/created");
    expect(screen.getByText("Ring the bell")).toBeInTheDocument();
    const sent = JSON.parse(String(posts(mock, "/v1/bookings")[0]?.body));
    expect(sent).toEqual({
      provider_id: "prv_1",
      service_id: "svc_1",
      option_ids: ["opt_1"],
      start: TEN,
      attendee_id: "att_1",
      policy_version_id: "pol_1",
      accepted_total_minor: 50000,
    });

    act(() => window.history.back());
    expect(await screen.findByRole("link", { name: "Book Haircut" })).toBeInTheDocument();
    expect(address()).toBe("/p/bole-hair");
  });

  it("sends a guest to sign in and back to the same review step", async () => {
    stub({ "/v1/me": () => apiError(401, "UNAUTHENTICATED", "Sign in.") });
    renderApp(REVIEW);
    await waitFor(() => expect(window.location.pathname).toBe("/sign-in"));
    expect(new URLSearchParams(window.location.search).get("return_to")).toBe(REVIEW);
  });

  it("sends one request for two quick presses", async () => {
    let answer: (r: Response) => void = () => {};
    const mock = stub({ "/v1/bookings": () => new Promise<Response>((resolve) => (answer = resolve)) });
    renderApp(REVIEW);
    const button = await pressConfirm();
    fireEvent.click(button);
    expect(button).toBeDisabled();
    expect(posts(mock, "/v1/bookings")).toHaveLength(1);
    await act(async () => answer(json(201, { success: true, data: booking })));
    expect(await screen.findByRole("heading", { name: "Booking confirmed" })).toBeInTheDocument();
  });

  it("shows the deposit, the deadline and how to pay before confirming", async () => {
    stub({
      "/v1/public/providers/bole-hair": () => ok({ ...page, payment_instructions: "Telebirr 0911" }),
      "/v1/quotes": () =>
        ok({ ...quote, deposit: money(15000), balance: money(35000), deposit_deadline_at: "2026-06-01T07:00:00Z", expires_at: "2026-06-01T07:00:00Z" }),
    });
    renderApp(REVIEW);
    expect(await screen.findByText("ETB 150")).toBeInTheDocument();
    expect(screen.getByText("ETB 350")).toBeInTheDocument();
    expect(screen.getByText(/Your booking is held until Mon, 1 Jun at 10:00 AM EAT/)).toBeInTheDocument();
    expect(screen.getByText("Telebirr 0911")).toBeInTheDocument();
  });

  it("asks for a quote again when the attendee changes", async () => {
    const mock = stub({
      "/v1/me/attendees": () => ok({ items: [attendee, { ...attendee, id: "att_2", kind: "dependent", display_name: "Liya" }] }),
    });
    renderApp(REVIEW);
    fireEvent.click(await screen.findByRole("radio", { name: "Liya" }));
    await waitFor(() => expect(posts(mock, "/v1/quotes")).toHaveLength(2));
    expect(JSON.parse(String(posts(mock, "/v1/quotes")[1]?.body)).attendee_id).toBe("att_2");
    expect(address()).toContain("attendee=att_2");
  });

  it.each([
    ["confirmed", "not_required", "Booking confirmed"],
    ["pending", "not_required", "Request sent"],
    ["pending", "awaiting", "Waiting for your deposit"],
    ["expired", "released", "Expired"],
  ])("names a %s booking with %s payment", async (status, payment_status, headline) => {
    stub({ "/v1/bookings/bkg_1": () => ok({ ...booking, status, payment_status, expires_at: "2026-06-01T07:00:00Z" }) });
    renderApp("/bookings/bkg_1/created");
    expect(await screen.findByRole("heading", { name: headline })).toBeInTheDocument();
  });
});

describe("several services in one visit", () => {
  it("adds up their time and price, and books them together", async () => {
    const two = { ...quote, price: money(70000), total: money(70000), balance: money(70000) };
    const mock = stub({ "/v1/quotes": () => ok(two) });
    renderApp("/p/bole-hair/book?step=service&service=svc_1");
    fireEvent.click(await screen.findByRole("checkbox", { name: /Shave/ }));
    expect(await screen.findByText("ETB 700")).toBeInTheDocument();
    expect(address()).toContain("service=svc_1%2Csvc_2");
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));

    fireEvent.click(await screen.findByRole("button", { name: "10:00 AM EAT" }));
    // Only Hana does both.
    expect(screen.getByRole("option", { name: "Hana" })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "Dawit" })).not.toBeInTheDocument();
    const asked = new URL(String(mock.mock.calls.map(([url]) => String(url)).find((u) => u.includes("/availability"))), "http://x");
    expect([asked.searchParams.get("service_id"), asked.searchParams.get("added_service_ids")]).toEqual(["svc_1", "svc_2"]);
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));

    expect(await screen.findByText("Haircut + Shave")).toBeInTheDocument();
    expect(await screen.findByText("ETB 200")).toBeInTheDocument();
    await pressConfirm();
    await screen.findByRole("heading", { name: "Booking confirmed" });
    expect(JSON.parse(String(posts(mock, "/v1/bookings")[0]?.body))).toMatchObject({ service_id: "svc_1", added_service_ids: ["svc_2"] });
  });

  it("asks for another time once the services change", async () => {
    stub();
    renderApp(`/p/bole-hair/book?step=service&service=svc_1&start=${encodeURIComponent(TEN)}`);
    fireEvent.click(await screen.findByRole("checkbox", { name: /Shave/ }));
    await waitFor(() => expect(address()).toContain("svc_2"));
    expect(address()).not.toContain("start=");
  });

  it("closes services that need another policy or another person", async () => {
    const [cut, shave] = page.services;
    const services = [
      { ...cut, policy_version_id: "pol_1" },
      { ...shave, policy_version_id: "pol_2" },
      { ...shave, id: "svc_3", name: "Nails", policy_version_id: "pol_1", eligible_staff_ids: ["stf_2"] },
    ];
    stub({ "/v1/public/providers/bole-hair": () => ok({ ...page, services }) });
    renderApp("/p/bole-hair/book?step=service");
    fireEvent.click(await screen.findByRole("checkbox", { name: /Haircut/ }));
    await waitFor(() => expect(screen.getByRole("checkbox", { name: /Shave/ })).toBeDisabled());
    expect(screen.getByRole("checkbox", { name: /Nails/ })).toBeDisabled();
    expect(screen.getAllByText(messages.bookSeparately)).toHaveLength(2);
    fireEvent.click(screen.getByRole("checkbox", { name: /Haircut/ }));
    await waitFor(() => expect(screen.getByRole("checkbox", { name: /Shave/ })).toBeEnabled());
  });
});

describe("service and options (BKG-01)", () => {
  it("keeps both of two quick taps and shows them at once", async () => {
    const wash = page.services[0]?.options[0];
    const two = [wash, { ...wash, id: "opt_2", name: "Beard" }];
    stub({ "/v1/public/providers/bole-hair": () => ok({ ...page, services: [{ ...page.services[0], options: two }] }) });
    renderApp("/p/bole-hair/book?step=service&service=svc_1");
    const first = await screen.findByRole("checkbox", { name: /Wash/ });
    const second = screen.getByRole("checkbox", { name: /Beard/ });
    first.click();
    second.click();
    await waitFor(() => expect(address()).toContain("options=opt_1%2Copt_2"));
    expect(first).toBeChecked();
    expect(second).toBeChecked();
    expect(screen.getByText("ETB 700")).toBeInTheDocument();
  });
});

describe("times (BKG-02)", () => {
  const TIME = "/p/bole-hair/book?step=time&service=svc_1";

  it("offers the next range when no day has a time", async () => {
    const mock = stub({ "/v1/providers/prv_1/availability": () => ok(availability([])) });
    renderApp(TIME);
    expect(await screen.findByText(messages.noTimesInRange)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: messages.nextDays }));
    await waitFor(() => expect(mock.mock.calls.some(([u]) => String(u).includes("from_date=2026-06-15"))).toBe(true));
    expect(screen.getByRole("button", { name: messages.previousDays })).toBeInTheDocument();
  });

  it("reloads on focus and says when the chosen time went", async () => {
    let starts = [NINE, TEN];
    stub({ "/v1/providers/prv_1/availability": () => ok(availability(starts)) });
    renderApp(`${TIME}&start=${encodeURIComponent(TEN)}`);
    const next = await screen.findByRole("button", { name: "Continue" });
    await waitFor(() => expect(screen.getByRole("button", { name: "10:00 AM EAT" })).toHaveAttribute("aria-pressed", "true"));
    expect(next).toBeEnabled();
    starts = [NINE];
    act(() => void document.dispatchEvent(new Event("visibilitychange", { bubbles: true })));
    expect(await screen.findByText(messages.timeJustTaken)).toBeInTheDocument();
    expect(next).toBeDisabled();
  });

  it("drops options and staff the service no longer has", async () => {
    const mock = stub();
    renderApp(`${TIME}&options=opt_gone&staff=stf_2`);
    await screen.findByRole("button", { name: "9:00 AM EAT" });
    const url = String(mock.mock.calls.find(([u]) => String(u).includes("/availability"))?.[0]);
    expect(url).not.toContain("option_ids");
    expect(url).not.toContain("staff_id");
  });

  it("explains a service that is gone", async () => {
    stub();
    renderApp("/p/bole-hair/book?step=time&service=svc_old");
    expect(await screen.findByText(messages.serviceGone)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Continue" }));
    expect(await screen.findByText(messages.serviceRequired)).toBeInTheDocument();
  });
});

describe("booking failures (J-C04, BKG-05, BKG-06)", () => {
  it("returns to the times with the reason when the slot was taken, keeping the choices", async () => {
    stub({
      "/v1/bookings": () => apiError(409, "SLOT_UNAVAILABLE", "taken"),
      "/v1/providers/prv_1/availability": () => ok(availability([NINE])),
    });
    renderApp(`${REVIEW}&options=opt_1&staff=stf_1`);
    await pressConfirm();
    expect(await screen.findByText(messages.slotTaken)).toBeInTheDocument();
    expect(address()).toBe("/p/bole-hair/book?step=time&service=svc_1&options=opt_1&staff=stf_1");
    await screen.findByRole("button", { name: "9:00 AM EAT" });
    expect(screen.queryByText(messages.timeJustTaken)).not.toBeInTheDocument();
  });

  it("does not offer the rejected time again from a stale list", async () => {
    const day = (local_date: string, starts: string[]) => ({ local_date, slots: starts.map(slot) });
    stub({
      "/v1/quotes": () => apiError(409, "SLOT_UNAVAILABLE", "taken"),
      "/v1/providers/prv_1/availability": () =>
        ok({ time_zone: page.time_zone, days: [day("2026-06-01", ["2026-06-01T12:00:00Z"]), day("2026-06-02", [NINE, TEN])] }),
    });
    renderApp(REVIEW);
    // The day stays open; the time has to be chosen again.
    expect(await screen.findByRole("button", { name: "10:00 AM EAT" })).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByRole("button", { name: "Continue" })).toBeDisabled();
  });

  it("shows quote limits and keeps Confirm disabled", async () => {
    stub({ "/v1/quotes": () => apiError(422, "PENDING_LIMIT_REACHED", "limit") });
    renderApp(REVIEW);
    expect(await screen.findByText(messages.pendingLimit)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: messages.myBookings })).toHaveAttribute("href", "/bookings");
    expect(await confirmButton()).toBeDisabled();
  });

  it("shows old and new terms, then books under the new ones with a new key", async () => {
    let current = quote;
    let first = true;
    const mock = stub({
      "/v1/quotes": () => ok(current),
      "/v1/bookings": () => {
        if (first) {
          first = false;
          current = { ...quote, policy_version_id: "pol_2", total: money(70000), price: money(70000) };
          return apiError(409, "PRICE_CHANGED", "changed");
        }
        return json(201, { success: true, data: booking });
      },
    });
    renderApp(REVIEW);
    await pressConfirm();
    const modal = await screen.findByRole("dialog", { name: messages.termsChanged });
    expect(within(modal).getByText("Total ETB 500")).toBeInTheDocument();
    expect(within(modal).getByText("Total ETB 700")).toBeInTheDocument();
    fireEvent.click(within(modal).getByRole("button", { name: messages.continueNewTerms }));
    expect(posts(mock, "/v1/bookings")).toHaveLength(1);
    await pressConfirm();
    await screen.findByRole("heading", { name: "Booking confirmed" });
    const [a, b] = posts(mock, "/v1/bookings");
    expect(JSON.parse(String(b?.body))).toMatchObject({ policy_version_id: "pol_2", accepted_total_minor: 70000 });
    expect(keyOf(b)).not.toBe(keyOf(a));
  });

  it("AC-013: after 15 seconds without an answer, retries with the same key", async () => {
    let answers = 0;
    const mock = stub({
      "/v1/bookings": (init) => {
        answers += 1;
        if (answers > 1) {
          return json(201, { success: true, data: booking });
        }
        return new Promise<Response>((_, reject) => {
          init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
        });
      },
    });
    renderApp(REVIEW);
    const button = await confirmButton();
    await waitFor(() => expect(button).toBeEnabled());
    vi.useFakeTimers({ now: new Date("2026-06-01T06:00:00Z") });
    fireEvent.click(button);
    await act(async () => vi.advanceTimersByTimeAsync(WRITE_TIMEOUT_MS - 1));
    expect(address()).toBe(REVIEW);
    await act(async () => vi.advanceTimersByTimeAsync(1));
    expect(address()).toBe("/book/unknown");
    vi.useRealTimers();

    expect(await screen.findByText(messages.unknownOutcome)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: messages.checkMyBookings })).toHaveAttribute("href", "/bookings");
    expect(screen.getByText("Bole Hair Studio")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: messages.tryAgain }));
    expect(await screen.findByRole("heading", { name: "Booking confirmed" })).toBeInTheDocument();
    const [a, b] = posts(mock, "/v1/bookings");
    expect(keyOf(b)).toBe(keyOf(a));
    expect(b?.body).toBe(a?.body);
  });

  it("keeps the key when the customer goes back and confirms the same request", async () => {
    let answers = 0;
    const mock = stub({
      "/v1/bookings": () => {
        answers += 1;
        return answers === 1 ? apiError(500, "INTERNAL_ERROR", "internal server error") : json(201, { success: true, data: booking });
      },
    });
    renderApp(REVIEW);
    await pressConfirm();
    await screen.findByText(messages.unknownOutcome);
    act(() => window.history.back());
    await pressConfirm();
    await screen.findByRole("heading", { name: "Booking confirmed" });
    const [a, b] = posts(mock, "/v1/bookings");
    expect(keyOf(b)).toBe(keyOf(a));
  });

  it("lets the customer retry at once after a dropped connection", async () => {
    let answers = 0;
    stub({
      "/v1/bookings": () => {
        answers += 1;
        return answers === 1 ? Promise.reject(new TypeError("connection reset")) : json(201, { success: true, data: booking });
      },
    });
    renderApp(REVIEW);
    await pressConfirm();
    const again = await screen.findByRole("button", { name: messages.tryAgain });
    await waitFor(() => expect(again).toBeEnabled());
    fireEvent.click(again);
    expect(await screen.findByRole("heading", { name: "Booking confirmed" })).toBeInTheDocument();
  });

  it("stays put when the retry has no answer either", async () => {
    stub({ "/v1/bookings": () => apiError(500, "INTERNAL_ERROR", "internal server error") });
    renderApp(REVIEW);
    await pressConfirm();
    fireEvent.click(await screen.findByRole("button", { name: messages.tryAgain }));
    expect(await screen.findByText(messages.stillUnknown)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: messages.tryAgain })).toBeEnabled();
  });

  it("offers only a fresh start once the key is gone", async () => {
    stub({ "/v1/bookings": () => apiError(500, "INTERNAL_ERROR", "internal server error") });
    renderApp(REVIEW);
    await pressConfirm();
    await screen.findByText(messages.unknownOutcome);
    const state: unknown = window.history.state;
    clearAttempt(); // what a refresh does to memory
    document.body.innerHTML = "";
    window.history.replaceState(state, "", "/book/unknown");
    const { App } = await import("../../App");
    const { render } = await import("@testing-library/react");
    render(<App />);
    expect(await screen.findByRole("link", { name: messages.startAgain })).toHaveAttribute(
      "href",
      expect.stringContaining("step=time&service=svc_1"),
    );
    expect(screen.queryByRole("button", { name: messages.tryAgain })).not.toBeInTheDocument();
  });
});

describe("my bookings and detail", () => {
  it("lists bookings by scope with their status", async () => {
    const mock = stub({ "/v1/bookings": () => ok({ items: [{ ...booking, status: "pending", payment_status: "awaiting" }], next_cursor: null }) });
    renderApp("/bookings");
    expect(await screen.findByRole("link", { name: "Haircut" })).toHaveAttribute("href", "/bookings/bkg_1");
    expect(screen.getByText("Waiting for deposit")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "Past" }));
    await waitFor(() => expect(mock.mock.calls.some(([u]) => String(u).includes("scope=past"))).toBe(true));
  });

  it("explains empty lists", async () => {
    stub({ "/v1/bookings": () => ok({ items: [], next_cursor: null }) });
    renderApp("/bookings");
    expect(await screen.findByText(messages.noUpcoming)).toBeInTheDocument();
  });

  it("shows one booking with its history, and hides others", async () => {
    stub();
    renderApp("/bookings/bkg_1");
    expect(await screen.findByRole("heading", { name: "Haircut" })).toBeInTheDocument();
    expect(await screen.findByText("Booked")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: page.name })).toHaveAttribute("href", "/p/bole-hair");
  });

  it("answers someone else's booking with the not found page", async () => {
    stub();
    renderApp("/bookings/bkg_other");
    expect(await screen.findByText(messages.notFound)).toBeInTheDocument();
  });
});

describe("cancelling (CUS-02, CUS-04)", () => {
  const preview = {
    late: false,
    consequence: "none",
    deposit_effect: money(0),
    cutoff_at: "2026-06-01T07:00:00Z",
  };
  const late = { ...preview, late: true, consequence: "strike" };
  const PREVIEW = "/v1/bookings/bkg_1/cancellation-preview";
  const CANCEL = "/v1/bookings/bkg_1/cancel";

  async function openModal() {
    fireEvent.click(await screen.findByRole("button", { name: messages.cancelBooking }));
    const dialog = await screen.findByRole("dialog", { name: messages.cancelBooking });
    const submit = within(dialog).getByRole("button", { name: messages.cancelBooking });
    await waitFor(() => expect(submit).toBeEnabled());
    return { dialog, submit };
  }

  it("cancels on time and shows the cancelled booking", async () => {
    let current: Record<string, unknown> = booking;
    const mock = stub({
      [PREVIEW]: () => ok(preview),
      "/v1/bookings/bkg_1": () => ok(current),
      [CANCEL]: () => {
        current = { ...booking, version: 2, status: "cancelled", status_reason: "Travelling" };
        return ok(current);
      },
    });
    renderApp("/bookings/bkg_1");
    const { dialog, submit } = await openModal();
    expect(within(dialog).getByText(messages.cancelOnTime)).toBeInTheDocument();
    expect(within(dialog).queryByRole("checkbox")).not.toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText(messages.reasonOptional), { target: { value: " Travelling " } });
    fireEvent.click(submit);
    expect(await screen.findByText(messages.bookingCancelled)).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByText("Travelling")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: messages.bookAgain })).toHaveAttribute("href", "/p/bole-hair");
    expect(JSON.parse(String(posts(mock, CANCEL)[0]?.body))).toEqual({
      expected_version: 1,
      acknowledge_consequence: false,
      reason: "Travelling",
    });
  });

  it("AC-026: a late cancellation names the consequence and needs the acknowledgement", async () => {
    const mock = stub({ [PREVIEW]: () => ok(late), [CANCEL]: () => ok({ ...booking, version: 2, status: "cancelled" }) });
    renderApp("/bookings/bkg_1");
    const { dialog, submit } = await openModal();
    expect(within(dialog).getByText(messages.cancelStrike)).toBeInTheDocument();
    fireEvent.click(submit);
    expect(await within(dialog).findByText(messages.acknowledgeRequired)).toBeInTheDocument();
    expect(posts(mock, CANCEL)).toHaveLength(0);
    fireEvent.click(within(dialog).getByRole("checkbox", { name: messages.acknowledge }));
    fireEvent.click(submit);
    await waitFor(() => expect(posts(mock, CANCEL)).toHaveLength(1));
    expect(JSON.parse(String(posts(mock, CANCEL)[0]?.body))).toMatchObject({ acknowledge_consequence: true });
  });

  it("shows the consequence when the cutoff passes while the window is open", async () => {
    let previews = 0;
    stub({
      [PREVIEW]: () => ok(previews++ === 0 ? preview : late),
      [CANCEL]: () => apiError(422, "CONSEQUENCE_NOT_ACKNOWLEDGED", "Confirm the late cancellation terms."),
    });
    renderApp("/bookings/bkg_1");
    const { dialog, submit } = await openModal();
    fireEvent.click(submit);
    expect(await within(dialog).findByRole("checkbox", { name: messages.acknowledge })).not.toBeChecked();
    expect(within(dialog).getByText(messages.cancelStrike)).toBeInTheDocument();
  });

  it("explains a booking that changed or ended meanwhile and reloads it", async () => {
    let reads = 0;
    let answer = apiError(409, "BOOKING_CHANGED", "x");
    stub({
      [PREVIEW]: () => ok(preview),
      "/v1/bookings/bkg_1": () => ok(reads++ === 0 ? booking : { ...booking, version: 2, status: "declined" }),
      [CANCEL]: () => answer,
    });
    renderApp("/bookings/bkg_1");
    const { dialog, submit } = await openModal();
    fireEvent.click(submit);
    expect(await within(dialog).findByText(messages.bookingChanged)).toBeInTheDocument();
    answer = apiError(409, "INVALID_TRANSITION", "x");
    fireEvent.click(submit);
    expect(await within(dialog).findByText(messages.alreadyEnded)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: messages.refresh }));
    expect(await screen.findByText("Declined")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("says that a request is free to cancel and cannot be rescheduled", async () => {
    const request = { ...booking, status: "pending", awaiting_approval: true, expires_at: "2026-06-01T08:00:00Z" };
    stub({ "/v1/bookings/bkg_1": () => ok(request), [PREVIEW]: () => ok(preview) });
    renderApp("/bookings/bkg_1");
    expect(await screen.findByText(messages.requestsFixed)).toBeInTheDocument();
    expect(screen.getByText("Requested")).toBeInTheDocument();
    const { dialog } = await openModal();
    expect(within(dialog).getByText(messages.cancelRequestFree)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: messages.keepBooking }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("offers no cancellation once the appointment is over", async () => {
    vi.setSystemTime(new Date(booking.appointment.end));
    stub();
    renderApp("/bookings/bkg_1");
    expect(await screen.findByText("Booked")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: messages.cancelBooking })).not.toBeInTheDocument();
  });
});
