import { screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import type { SavedCalendar } from "../../lib/offlineCalendar";
import { renderApp, stubFetch } from "../../test/harness";
import "../../test/pages";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));
const store = vi.hoisted(() => ({ saved: null as SavedCalendar | null }));
vi.mock("../../lib/offlineCalendar", () => ({
  readCalendar: async () => store.saved,
  saveCalendar: async () => undefined,
  pruneCalendars: async () => undefined,
  forgetCalendars: async () => undefined,
}));
afterEach(() => vi.unstubAllGlobals());

const noNetwork = () => Promise.reject(new TypeError("Failed to fetch"));

it("opens the saved calendar when the API can't even say who is signed in", async () => {
  stubFetch({ "/v1/me": noNetwork });
  store.saved = {
    providerId: "prv_1", providerName: "Selam Salon", userId: "usr_1", mode: "day", dates: ["2026-06-02"], savedAt: Date.parse("2026-06-02T06:00:00Z"),
    calendar: { time_zone: "Africa/Addis_Ababa", staff: [{ id: "stf_1", display_name: "Hana" }], items: [], time_off: [], working: [], generated_at: "2026-06-02T06:00:00Z" },
  };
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
