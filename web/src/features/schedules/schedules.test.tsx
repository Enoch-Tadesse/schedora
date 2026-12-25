import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { Membership } from "../../lib/api";
import { messages } from "../../lib/messages";
import type { AffectedBooking, Schedule } from "../../lib/scheduleApi";
import { localSpan, startValues, withAllDay } from "./timeOff";
import { apiError, json, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import "../../test/pages";

vi.mock("../../sw/register", () => ({
  registerServiceWorker: vi.fn(),
  applyServiceWorkerUpdate: vi.fn(),
}));

afterEach(() => {
  vi.unstubAllGlobals();
});

const P = "/v1/providers/prv_1";

function me(role: Membership["role"]) {
  return {
    user: {
      id: "usr_01",
      display_name: "Meron Alemu",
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
    },
    memberships: [
      {
        id: "mbr_1",
        provider: { id: "prv_1", slug: "selam-salon", name: "Selam Salon", status: "verified" },
        role,
        staff_id: role === "staff" ? "stf_1" : null,
      },
    ],
  };
}

const staff = [
  { id: "stf_1", display_name: "Hana", bookable: true, deleted_at: null },
  { id: "stf_2", display_name: "Dawit", bookable: true, deleted_at: null },
];

function schedule(overrides: Partial<Schedule> = {}): Schedule {
  return {
    time_zone: "Africa/Addis_Ababa",
    from_date: "2020-01-01",
    to_date: "2020-04-01",
    rules: [],
    breaks: [],
    time_off: [],
    ...overrides,
  };
}

const hanasWeek = schedule({
  rules: [
    { id: "rul_1", weekday: 0, start_local: "09:00", end_local: "17:00", effective_from: "2020-01-01", effective_to: null },
    { id: "rul_2", weekday: 4, start_local: "20:00", end_local: "02:00", effective_from: "2020-01-01", effective_to: null },
  ] as Schedule["rules"],
  breaks: [{ id: "brk_1", rule_id: "rul_1", start_local: "12:00", end_local: "13:00" }] as Schedule["breaks"],
  time_off: [
    { id: "tof_1", staff_id: "stf_1", kind: "manual_block", during: { start: "2020-01-02T06:00:00Z", end: "2020-01-02T07:00:00Z" }, reason: null },
    { id: "tof_2", staff_id: "stf_1", kind: "leave", during: { start: "2020-01-05T21:00:00Z", end: "2020-01-06T21:00:00Z" }, reason: null },
  ] as Schedule["time_off"],
});

function affected(id: string, name: string, overrides: Partial<AffectedBooking> = {}): AffectedBooking {
  return {
    booking_id: id,
    version: 1,
    status: "confirmed",
    staff_id: "stf_1",
    service_id: "svc_1",
    appointment: { start: "2030-06-04T07:00:00Z", end: "2030-06-04T07:45:00Z" },
    service_name: "Haircut",
    attendee_first_name: name,
    reason: "outside_hours",
    movable: true,
    replacement_candidates: [{ staff_id: "stf_2", display_name: "Dawit" }],
    ...overrides,
  } as AffectedBooking;
}

const service = { id: "svc_1", name: "Haircut", eligible_staff_ids: ["stf_1", "stf_2"], options: [], price: { amount_minor: 50000, currency: "ETB" } };

function open(role: Membership["role"], handlers: Record<string, FetchHandler> = {}, path = "/business/schedules") {
  const fetch = stubFetch({
    "/v1/me": () => ok(me(role).user),
    "/v1/me/memberships": () => ok({ items: me(role).memberships }),
    [`${P}/staff`]: () => ok({ items: staff }),
    [`${P}/services`]: () => ok({ items: [service] }),
    [`${P}/schedule`]: () => ok(schedule()),
    [`${P}/staff/stf_1/schedule`]: () => ok(hanasWeek),
    [`${P}/staff/stf_2/schedule`]: () => ok(schedule()),
    ...handlers,
  });
  renderApp(path);
  return fetch;
}

const sent = (init: RequestInit | undefined) => JSON.parse(String(init?.body)) as Record<string, unknown>;

/** Opens Hana's weekly hours and sends them on unchanged. */
async function reviewHours() {
  fireEvent.click(await screen.findByRole("button", { name: "Edit weekly hours, Hana" }));
  const drawer = await screen.findByRole("dialog", { name: "Working hours of Hana" });
  fireEvent.click(within(drawer).getByRole("button", { name: messages.reviewChanges }));
  await screen.findByRole("heading", { name: messages.reviewChanges });
}

describe("PRV-17 Schedules", () => {
  it("shows hours, breaks and time off, and says who cannot be booked", async () => {
    open("owner");
    const hana = await screen.findByRole("region", { name: "Hana" });
    expect(within(hana).getByText("09:00 – 17:00")).toBeInTheDocument();
    expect(within(hana).getByText("Break 12:00 – 13:00")).toBeInTheDocument();
    expect(within(hana).getByText(messages.endsNextDay)).toBeInTheDocument();
    expect(within(hana).getByText("Mon, 6 Jan")).toBeInTheDocument();
    const dawit = await screen.findByRole("region", { name: "Dawit" });
    expect(within(dawit).getByText(messages.noWorkingHours)).toBeInTheDocument();
  });

  it("lets a receptionist only add and remove blocks", async () => {
    open("receptionist");
    const hana = await screen.findByRole("region", { name: "Hana" });
    expect(within(hana).getByRole("button", { name: "Add block, Hana" })).toBeInTheDocument();
    expect(within(hana).queryByRole("button", { name: /Edit/ })).toBeNull();
    expect(within(hana).getAllByRole("button", { name: /^Remove/ })).toHaveLength(1);
    fireEvent.click(within(hana).getByRole("button", { name: "Add block, Hana" }));
    const drawer = await screen.findByRole("dialog", { name: messages.addBlock });
    expect(within(drawer).queryByLabelText(messages.kind)).toBeNull();
  });

  it("shows staff only their own calendar, to read", async () => {
    open("staff");
    await screen.findByRole("region", { name: "Hana" });
    expect(screen.queryByRole("region", { name: "Dawit" })).toBeNull();
    expect(screen.queryByRole("button", { name: /Edit|Add|Remove/ })).toBeNull();
  });
});

describe("PRV-18 Weekly hours", () => {
  it("refuses overlapping hours before anything is sent", async () => {
    const fetch = open("owner");
    fireEvent.click(await screen.findByRole("button", { name: "Edit weekly hours, Hana" }));
    const drawer = await screen.findByRole("dialog", { name: "Working hours of Hana" });
    fireEvent.click(within(drawer).getByRole("button", { name: "Add hours, Monday" }));
    fireEvent.click(within(drawer).getByRole("button", { name: messages.reviewChanges }));
    expect(await within(drawer).findByText(messages.hoursOverlap)).toBeInTheDocument();
    expect(fetch.mock.calls.some(([url]) => String(url).includes("schedule-changes"))).toBe(false);
  });
});

describe("PRV-19 Time off", () => {
  it("keeps an absence to one day when it is made all day", () => {
    const v = startValues("stf_1", true, true, "Africa/Addis_Ababa", Date.parse("2026-06-09T09:00:00Z"));
    expect(localSpan(withAllDay(v, true))).toEqual({ start: "2026-06-09T00:00", end: "2026-06-10T00:00" });
    expect(withAllDay(withAllDay(v, true), false)).toEqual(v);
  });

  it("keeps an open editor through a lost connection", async () => {
    open("owner");
    fireEvent.click(await screen.findByRole("button", { name: "Edit weekly hours, Hana" }));
    const drawer = await screen.findByRole("dialog", { name: "Working hours of Hana" });
    fireEvent.change(within(drawer).getAllByLabelText(messages.startTime)[0] as HTMLElement, { target: { value: "10:30" } });
    act(() => void window.dispatchEvent(new Event("offline")));
    const submit = within(drawer).getByRole("button", { name: messages.reviewChanges });
    expect(submit).toBeDisabled();
    act(() => void window.dispatchEvent(new Event("online")));
    await waitFor(() => expect(submit).toBeEnabled());
    expect(within(drawer).getAllByLabelText(messages.startTime)[0]).toHaveValue("10:30");
  });
});

describe("PRV-21 Review changes", () => {
  const preview = (list: AffectedBooking[], hash = "h1") => ({ preview_hash: hash, time_zone: "Africa/Addis_Ababa", affected: list });

  it("settles every booking and applies", async () => {
    let body: Record<string, unknown> = {};
    open("owner", {
      [`${P}/schedule-changes/preview`]: () => ok(preview([affected("bkg_1", "Abebe"), affected("bkg_2", "Sara", { replacement_candidates: [] })])),
      [`${P}/schedule-changes`]: (init) => {
        body = sent(init);
        return ok({ applied: true, staff_versions: { stf_1: 2 }, resolved: [] });
      },
    });
    await reviewHours();
    expect(await screen.findByText(messages.customersToldFree)).toBeInTheDocument();
    const abebe = screen.getByRole("listitem", { name: "Abebe, Haircut" });
    expect(within(abebe).getByLabelText(messages.giveTo)).toHaveValue("stf_2");
    const sara = screen.getByRole("listitem", { name: "Sara, Haircut" });

    // Nothing is sent while a booking has no answer.
    fireEvent.click(screen.getByRole("button", { name: messages.applyChanges }));
    expect(await within(sara).findByText("Required")).toBeInTheDocument();
    expect(body).toEqual({});

    fireEvent.change(within(sara).getByLabelText(messages.resolveWith), { target: { value: "cancel" } });
    fireEvent.change(within(sara).getByLabelText(messages.tellCustomer), { target: { value: "Hana is away" } });
    fireEvent.click(screen.getByRole("button", { name: messages.applyChanges }));
    expect(await screen.findByText(messages.changesApplied)).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "Schedules" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(body["preview_hash"]).toBe("h1");
    expect(body["resolutions"]).toEqual([
      { booking_id: "bkg_1", expected_version: 1, action: "reassign", staff_id: "stf_2" },
      { booking_id: "bkg_2", expected_version: 1, action: "cancel", reason: "Hana is away" },
    ]);
  });

  it("loads the review again when bookings changed, and keeps the answers that still hold", async () => {
    let previews = 0;
    open("owner", {
      [`${P}/schedule-changes/preview`]: () => {
        previews += 1;
        const first = affected("bkg_1", "Abebe", { replacement_candidates: [] });
        return ok(previews === 1 ? preview([first]) : preview([first, affected("bkg_3", "Liya")], "h2"));
      },
      [`${P}/schedule-changes`]: () => apiError(409, "SCHEDULE_PREVIEW_STALE", "Stale."),
    });
    await reviewHours();
    const abebe = await screen.findByRole("listitem", { name: "Abebe, Haircut" });
    fireEvent.change(within(abebe).getByLabelText(messages.resolveWith), { target: { value: "cancel" } });
    fireEvent.change(within(abebe).getByLabelText(messages.tellCustomer), { target: { value: "Closed" } });
    fireEvent.click(screen.getByRole("button", { name: messages.applyChanges }));
    expect(await screen.findByRole("listitem", { name: "Liya, Haircut" })).toBeInTheDocument();
    expect(screen.getAllByText(messages.previewStale).length).toBeGreaterThan(0);
    expect(within(screen.getByRole("listitem", { name: "Abebe, Haircut" })).getByLabelText(messages.tellCustomer)).toHaveValue("Closed");
  });

  it("puts a refusal on the booking it is about", async () => {
    open("owner", {
      [`${P}/schedule-changes/preview`]: () => ok(preview([affected("bkg_1", "Abebe"), affected("bkg_2", "Sara")])),
      [`${P}/schedule-changes`]: () =>
        json(409, { success: false, error: { code: "SLOT_UNAVAILABLE", message: "Taken.", details: { booking_id: "bkg_2" } } }),
    });
    await reviewHours();
    fireEvent.click(await screen.findByRole("button", { name: messages.applyChanges }));
    const sara = await screen.findByRole("listitem", { name: "Sara, Haircut" });
    expect(await within(sara).findByText(messages.timeTaken)).toBeInTheDocument();
    expect(within(screen.getByRole("listitem", { name: "Abebe, Haircut" })).queryByRole("alert")).toBeNull();
  });

  it("only cancels what cannot move", async () => {
    open("owner", {
      [`${P}/schedule-changes/preview`]: () =>
        ok(preview([affected("bkg_1", "Abebe", { status: "pending", movable: false, replacement_candidates: [] })])),
    });
    await reviewHours();
    const abebe = await screen.findByRole("listitem", { name: "Abebe, Haircut" });
    expect(within(abebe).getByText(messages.onlyDecline, { exact: false })).toBeInTheDocument();
    expect(within(abebe).queryByLabelText(messages.resolveWith)).toBeNull();
    expect(within(abebe).getByLabelText(messages.tellCustomer)).toBeInTheDocument();
  });

  it("returns to the editor with the change kept", async () => {
    open("owner", { [`${P}/schedule-changes/preview`]: () => ok(preview([])) });
    fireEvent.click(await screen.findByRole("button", { name: "Edit weekly hours, Hana" }));
    const drawer = await screen.findByRole("dialog", { name: "Working hours of Hana" });
    fireEvent.change(within(drawer).getAllByLabelText(messages.startTime)[0] as HTMLElement, { target: { value: "10:30" } });
    fireEvent.click(within(drawer).getByRole("button", { name: messages.reviewChanges }));
    expect(await screen.findByText(messages.nobodyAffected)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: messages.backToEdit }));
    const again = await screen.findByRole("dialog", { name: "Working hours of Hana" });
    expect(within(again).getAllByLabelText(messages.startTime)[0]).toHaveValue("10:30");
  });

  it("applies once, even when tapped again while it closes", async () => {
    let previews = 0;
    let commits = 0;
    open("owner", {
      [`${P}/schedule-changes/preview`]: () => {
        previews += 1;
        return ok(preview([]));
      },
      [`${P}/schedule-changes`]: () => {
        commits += 1;
        return ok({ applied: true, staff_versions: {}, resolved: [] });
      },
    });
    await reviewHours();
    const apply = await screen.findByRole("button", { name: messages.applyChanges });
    fireEvent.click(apply);
    await waitFor(() => expect(commits).toBe(1));
    for (let i = 0; i < 5; i += 1) {
      await act(async () => {
        await Promise.resolve();
      });
      fireEvent.click(apply);
    }
    expect(await screen.findByRole("heading", { name: "Schedules" })).toBeInTheDocument();
    expect(commits).toBe(1);
    expect(previews).toBe(1);
  });

  it("says what is wrong with a new time", async () => {
    open("owner", {
      [`${P}/schedule-changes/preview`]: () => ok(preview([affected("bkg_1", "Abebe")])),
      [`${P}/schedule-changes`]: () =>
        json(400, {
          success: false,
          error: { code: "VALIDATION_FAILED", message: "Some fields are not valid.", details: { booking_id: "bkg_1", fields: { start: "is already the time of this booking" } } },
        }),
    });
    await reviewHours();
    const abebe = await screen.findByRole("listitem", { name: "Abebe, Haircut" });
    fireEvent.change(within(abebe).getByLabelText(messages.resolveWith), { target: { value: "reschedule" } });
    fireEvent.click(screen.getByRole("button", { name: messages.applyChanges }));
    expect(await within(abebe).findByText("Is already the time of this booking")).toBeInTheDocument();
  });

  it("sends a visitor without a change to the schedules", async () => {
    open("owner", {}, "/business/schedules/review");
    await waitFor(() => expect(window.location.pathname).toBe("/business/schedules"));
  });
});

describe("eligibility from the staff page", () => {
  it("applies at once when nothing is affected and reviews otherwise", async () => {
    let list: AffectedBooking[] = [];
    const applied: unknown[] = [];
    open(
      "owner",
      {
        [`${P}/members`]: () => ok({ items: [] }),
        [`${P}/schedule-changes/preview`]: () => ok({ preview_hash: "h", time_zone: "Africa/Addis_Ababa", affected: list }),
        [`${P}/schedule-changes`]: (init) => {
          applied.push(sent(init)["changes"]);
          return ok({ applied: true, staff_versions: { stf_1: 2 }, resolved: [] });
        },
      },
      "/business/team/staff/stf_1",
    );
    fireEvent.click(await screen.findByRole("checkbox", { name: "Haircut" }));
    expect(await screen.findByText(messages.saved)).toBeInTheDocument();
    expect(applied).toEqual([[{ type: "set_service_eligibility", staff_id: "stf_1", service_ids: [] }]]);

    list = [affected("bkg_1", "Abebe", { reason: "not_eligible" })];
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "Haircut" })).toBeEnabled());
    fireEvent.click(screen.getByRole("checkbox", { name: "Haircut" }));
    expect(await screen.findByRole("heading", { name: messages.reviewChanges })).toBeInTheDocument();
    expect(applied).toHaveLength(1);
  });

  it("starts from the latest services and waits for each change", async () => {
    let mine = ["svc_1"];
    const lists: unknown[] = [];
    const names = { svc_1: "Haircut", svc_2: "Shave", svc_3: "Colour" };
    open(
      "owner",
      {
        [`${P}/members`]: () => ok({ items: [] }),
        [`${P}/services`]: () =>
          ok({ items: Object.entries(names).map(([id, name]) => ({ ...service, id, name, eligible_staff_ids: mine.includes(id) ? ["stf_1"] : [] })) }),
        [`${P}/schedule-changes/preview`]: () => ok({ preview_hash: "h", time_zone: "Africa/Addis_Ababa", affected: [] }),
        [`${P}/schedule-changes`]: (init) => {
          const [change] = sent(init)["changes"] as Array<{ service_ids: string[] }>;
          mine = change?.service_ids ?? [];
          lists.push(mine);
          return ok({ applied: true, staff_versions: { stf_1: 2 }, resolved: [] });
        },
      },
      "/business/team/staff/stf_1",
    );
    fireEvent.click(await screen.findByRole("checkbox", { name: "Shave" }));
    await waitFor(() => expect(lists).toHaveLength(1));
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "Colour" })).toBeEnabled());
    expect(screen.getByRole("checkbox", { name: "Shave" })).toBeChecked();
    mine = ["svc_2"]; // someone else took the haircut away meanwhile
    fireEvent.click(screen.getByRole("checkbox", { name: "Colour" }));
    await waitFor(() => expect(lists).toHaveLength(2));
    expect(lists).toEqual([
      ["svc_1", "svc_2"],
      ["svc_2", "svc_3"],
    ]);
  });
});
