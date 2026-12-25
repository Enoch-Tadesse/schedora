import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import type { SavedCalendar } from "../../lib/offlineCalendar";
import { apiError, ok, renderApp, stubFetch } from "../../test/harness";
import "../../test/pages";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));
const store = vi.hoisted(() => ({
  saved: null as SavedCalendar | null,
  forget: vi.fn(async () => undefined),
  prune: vi.fn(async () => undefined),
  save: vi.fn(async () => undefined),
}));
vi.mock("../../lib/offlineCalendar", () => ({
  readCalendar: async () => store.saved,
  saveCalendar: store.save,
  pruneCalendars: store.prune,
  forgetCalendars: store.forget,
}));
beforeEach(() => vi.clearAllMocks());
afterEach(() => vi.unstubAllGlobals());

const noNetwork = () => Promise.reject(new TypeError("Failed to fetch"));

const calendar = {
  time_zone: "Africa/Addis_Ababa", staff: [{ id: "stf_1", display_name: "Hana" }, { id: "stf_2", display_name: "Dawit" }],
  items: [], time_off: [], working: [], generated_at: "2026-06-02T06:00:00Z",
};
const saved: SavedCalendar = {
  providerId: "prv_1", providerName: "Selam Salon", userId: "usr_1", mode: "day", dates: ["2026-06-02"], savedAt: Date.parse("2026-06-02T06:00:00Z"), calendar,
};
const desk = {
  "/v1/me": () => ok({ id: "usr_1", display_name: "Meron", platform_role: "customer", identities: [] }),
  "/v1/me/memberships": () =>
    ok({ items: [{ id: "mem_1", role: "receptionist", staff_id: null, provider: { id: "prv_1", slug: "selam", name: "Selam Salon", status: "verified" } }] }),
  "/v1/providers/prv_1/staff": () => ok({ items: calendar.staff }),
  "/v1/providers/prv_1/booking-requests": () => ok({ items: [], next_cursor: null, total: 0 }),
  "/v1/providers/prv_1/calendar": () => ok(calendar),
};

it("opens the saved calendar when the API can't even say who is signed in", async () => {
  stubFetch({ "/v1/me": noNetwork });
  store.saved = saved;
  renderApp("/business/calendar");
  expect(await screen.findByText("Selam Salon, as of Tue, 2 Jun at 9:00 AM EAT")).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Hana" })).toBeInTheDocument();
  expect(window.location.pathname).toBe("/business/calendar");
});
it("says when this device has none", async () => {
  stubFetch({ "/v1/me": noNetwork });
  store.saved = null;
  renderApp("/business/calendar");
  expect(await screen.findByText(messages.noOfflineCalendar)).toBeInTheDocument();
});

it("forgets the saved calendar when the session has ended, however it ended", async () => {
  stubFetch({});
  renderApp("/");
  await waitFor(() => expect(store.forget).toHaveBeenCalled());
});

it("keeps the saved calendar when nobody can say whether the session has ended", async () => {
  stubFetch({ "/v1/me": () => apiError(401, "UNAUTHENTICATED", "Sign in."), "/v1/auth/refresh": noNetwork });
  store.saved = saved;
  renderApp("/business/calendar");
  expect(await screen.findByText(/^Selam Salon, as of /)).toBeInTheDocument();
  expect(store.forget).not.toHaveBeenCalled();
});

it("removes another account's calendar in every area of the app", async () => {
  stubFetch(desk);
  renderApp("/bookings");
  await waitFor(() => expect(store.prune).toHaveBeenCalledWith("usr_1", null, expect.any(Number)));
});

it("saves the whole calendar, never the view of one staff member", async () => {
  const fetchMock = stubFetch(desk);
  renderApp("/business/calendar?date=2026-06-02&staff=stf_1");
  await screen.findByRole("heading", { name: "Hana" });
  expect(store.save).not.toHaveBeenCalled();
  fireEvent.change(await screen.findByLabelText("Staff"), { target: { value: "" } });
  await waitFor(() => expect(store.save).toHaveBeenCalledWith(expect.objectContaining({ providerId: "prv_1", userId: "usr_1", dates: ["2026-06-02"] })));
  expect(fetchMock).toHaveBeenCalled();
});

it("keeps the way back when a day was not loaded", async () => {
  stubFetch(desk);
  store.saved = saved;
  renderApp("/business/calendar?date=2026-06-02");
  await screen.findByRole("heading", { name: "Hana" });
  act(() => void window.dispatchEvent(new Event("offline")));
  fireEvent.click(screen.getByRole("button", { name: messages.nextDay }));
  expect(await screen.findByText(messages.dayNotLoaded)).toBeInTheDocument();
  expect(screen.getByText(/^Selam Salon, as of /)).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: messages.previousDay }));
  await waitFor(() => expect(screen.queryByText(messages.dayNotLoaded)).not.toBeInTheDocument());
  expect(screen.getByRole("heading", { name: "Hana" })).toBeInTheDocument();
});
