import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { messages } from "../../lib/messages";
import { apiError, ok, renderApp, stubFetch, type FetchHandler } from "../../test/harness";
import "../../test/pages";
import { fileText, waitingText } from "./adminText";

vi.mock("../../sw/register", () => ({ registerServiceWorker: vi.fn(), applyServiceWorkerUpdate: vi.fn() }));
afterEach(() => vi.unstubAllGlobals());

const money = (amount_minor: number) => ({ amount_minor, currency: "ETB" });
const provider = {
  id: "prv_1",
  slug: "selam",
  name: "Selam Salon",
  category: "salon",
  business_phone_e164: "+251911000111",
  location: { lat: 9.01, lng: 38.76 },
  landmark: "Next to the Bole post office",
  sub_city: "Bole",
  woreda: "03",
  region: "Addis Ababa",
  status: "applied",
  reliability_score: 97.6,
  verified_at: null,
};
const applied = { id: "pap_1", status: "submitted", reason: null, missing_items: [], submitted_at: "2026-06-01T09:00:00Z", decided_at: null };
const empty = () => ok({ items: [], next_cursor: null });
const QUEUES = "/v1/admin/queues";

function open(path: string, handlers: Record<string, FetchHandler>) {
  const mock = stubFetch({
    "/v1/me": () => ok({ id: "usr_9", display_name: "Admin", platform_role: "admin", identities: [] }),
    [QUEUES]: () => ok({ applications: 1, disputes: 2, provider_failure_reports: 0 }),
    "/v1/admin/provider-applications": empty,
    "/v1/admin/cases": empty,
    ...handlers,
  });
  renderApp(path);
  return mock;
}
const bodyOf = (init: RequestInit | undefined): unknown => JSON.parse(String(init?.body));

describe("texts", () => {
  it.each([
    [0.4, "Waiting less than an hour"],
    [1.9, "Waiting 1 hour"],
    [47.9, "Waiting 47 hours"],
    [48, "Waiting 2 days"],
  ])("%d hours", (hours, text) => expect(waitingText(hours)).toBe(text));

  it("names a file by kind and size", () => {
    expect(fileText({ id: "a", content_type: "application/pdf", size_bytes: 1_300_000 })).toBe("PDF, 1.2 MB");
    expect(fileText({ id: "a", content_type: "image/png", size_bytes: 100 })).toBe("PNG, 1 KB");
  });
});

describe("queues (ADM-01)", () => {
  it("shows the counts and keeps the queue in the address", async () => {
    open("/admin", {
      "/v1/admin/provider-applications": () =>
        ok({ items: [{ application: applied, provider: { ...provider } }], next_cursor: null }),
      "/v1/admin/cases": (_, url) =>
        ok({
          items: url.includes("type=dispute")
            ? [{ id: "dsp_1", type: "dispute", booking_id: "bkg_1", provider: { id: "prv_1", name: "Selam Salon" }, customer: { id: "usr_1", display_name: "Dawit" }, opened_at: "2026-06-01T09:00:00Z", age_hours: 5, status: "open" }]
            : [],
          next_cursor: null,
        }),
    });
    expect(await screen.findByRole("link", { name: "Selam Salon" })).toHaveAttribute("href", "/admin/applications/pap_1");
    fireEvent.click(await screen.findByRole("link", { name: "Disputes 2" }));
    expect(await screen.findByRole("link", { name: "Dawit at Selam Salon" })).toHaveAttribute("href", "/admin/disputes/dsp_1");
    expect(screen.getByText("Waiting 5 hours")).toBeInTheDocument();
    expect(window.location.search).toBe("?queue=disputes");
    fireEvent.click(screen.getByRole("link", { name: "Reports 0" }));
    expect(await screen.findByText(messages.nothingWaiting)).toBeInTheDocument();
  });
});

describe("application review (ADM-02)", () => {
  const PATH = "/v1/admin/provider-applications/pap_1";
  const detail = () =>
    ok({
      application: applied,
      provider,
      documents: [{ id: "att_1", content_type: "application/pdf", size_bytes: 2048 }],
      setup: [
        { key: "policy", done: false },
        { key: "services", done: true },
      ],
    });

  it("asks for a reason and explains why a business can't be approved yet", async () => {
    const sent: unknown[] = [];
    open("/admin/applications/pap_1", {
      [PATH]: detail,
      [`${PATH}/decision`]: (init) => {
        sent.push(bodyOf(init));
        return apiError(409, "SETUP_INCOMPLETE", "incomplete");
      },
    });
    expect(await screen.findByRole("link", { name: "Document 1" })).toHaveAttribute("href", "/v1/attachments/att_1");
    fireEvent.click(screen.getByRole("button", { name: messages.approve }));
    expect(screen.getByText(messages.decisionReasonNeeded)).toBeInTheDocument();
    expect(sent).toHaveLength(0);
    fireEvent.change(screen.getByLabelText(messages.decisionReason), { target: { value: "All fine" } });
    fireEvent.click(screen.getByRole("button", { name: messages.approve }));
    expect(await screen.findByText(messages.noDefaultPolicy)).toBeInTheDocument();
    expect(sent).toEqual([{ status: "approved", reason: "All fine" }]);
  });

  it("refreshes the session before a document opens, and closes the tab when it may not", async () => {
    const FILE = "/v1/attachments/att_1";
    const tab = { opener: window, close: vi.fn(), location: { replace: vi.fn() } };
    vi.stubGlobal("open", vi.fn(() => tab));
    // What fetch answers for a redirect that it was told not to follow.
    const redirect = Object.defineProperties(new Response(null), { type: { value: "opaqueredirect" }, ok: { value: false }, status: { value: 0 } });
    const answers = [apiError(401, "UNAUTHENTICATED", "expired"), redirect, apiError(404, "NOT_FOUND", "gone")];
    const mock = open("/admin/applications/pap_1", {
      [PATH]: detail,
      [FILE]: () => answers.shift() ?? apiError(500, "INTERNAL_ERROR", "unexpected"),
      "/v1/auth/refresh": () => ok({}),
    });
    const link = await screen.findByRole("link", { name: "Document 1" });
    fireEvent.click(link);
    await waitFor(() => expect(tab.location.replace).toHaveBeenCalledWith(FILE));
    expect(mock.mock.calls.filter(([url]) => String(url) === "/v1/auth/refresh")).toHaveLength(1);
    expect(tab.close).not.toHaveBeenCalled();
    fireEvent.click(link);
    expect(await screen.findByText(messages.fileNotOpened)).toBeInTheDocument();
    expect(tab.close).toHaveBeenCalledTimes(1);
  });

  it("rejects with the missing items and returns to the queue", async () => {
    let sent: unknown;
    open("/admin/applications/pap_1", {
      [PATH]: detail,
      [`${PATH}/decision`]: (init) => {
        sent = bodyOf(init);
        return ok({ ...applied, status: "rejected" });
      },
    });
    fireEvent.change(await screen.findByLabelText(messages.decisionReason), { target: { value: "Blurred" } });
    fireEvent.click(screen.getByLabelText(messages.missingOwnerId));
    fireEvent.change(screen.getByLabelText(messages.missingOther), { target: { value: "Tax number" } });
    fireEvent.click(screen.getByRole("button", { name: messages.reject }));
    expect(await screen.findByText(messages.applicationTurnedDown)).toBeInTheDocument();
    expect(sent).toEqual({ status: "rejected", reason: "Blurred", missing_items: ["Owner ID", "Tax number"] });
    expect(window.location.pathname + window.location.search).toBe("/admin?queue=applications");
  });
});

describe("cases (ADM-03, ADM-04)", () => {
  const booking = {
    id: "bkg_1",
    version: 3,
    status: "no_show",
    service: { id: "svc_1", name: "Haircut", sensitive: false },
    staff: { id: "stf_1", display_name: "Hana" },
    appointment: { start: "2026-06-01T07:00:00Z", end: "2026-06-01T07:45:00Z" },
    time_zone: "Africa/Addis_Ababa",
    snapshot: { price: money(50000), options: [], total: money(50000), deposit: money(0), duration_minutes: 45 },
    payment_status: "not_required",
  };
  const dispute = { id: "dsp_1", booking_id: "bkg_1", claim_type: "attended_served", reason: "I was there at ten", attachment_ids: [], status: "open", outcome: null, resolution_note: null, created_at: "2026-06-01T09:00:00Z", resolved_at: null };
  const detail = {
    case: { id: "dsp_1", type: "dispute", booking_id: "bkg_1", provider: { id: "prv_1", name: "Selam Salon" }, customer: { id: "usr_1", display_name: "Dawit" }, opened_at: "2026-06-01T09:00:00Z", age_hours: 3, status: "open" },
    booking,
    history: [{ id: "h1", action: "no_show", actor_role: "receptionist", actor_display_name: "Sara", reason: "Did not come", before: null, after: {}, created_at: "2026-06-01T07:20:00Z" }],
    dispute,
    report: null,
    evidence: [],
    outcomes: ["completed", "provider_no_show", "upheld_no_show"],
  };

  it("states each effect and needs a decision and a note", async () => {
    let sent: unknown;
    let key: string | null = null;
    open("/admin/disputes/dsp_1", {
      "/v1/admin/cases/dispute/dsp_1": () => ok(detail),
      "/v1/admin/disputes/dsp_1/resolve": (init) => {
        sent = bodyOf(init);
        key = new Headers(init?.headers).get("Idempotency-Key");
        return ok({ ...dispute, status: "resolved" });
      },
    });
    expect(await screen.findByText("I was there at ten")).toBeInTheDocument();
    expect(screen.getByText("Did not come")).toBeInTheDocument();
    expect(screen.getAllByRole("radio")).toHaveLength(3);
    expect(screen.getByText(messages.outcomeCompletedEffect)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: messages.resolve }));
    expect(screen.getByText(messages.outcomeNeeded)).toBeInTheDocument();
    expect(screen.getByText(messages.explanationLength)).toBeInTheDocument();
    expect(sent).toBeUndefined();

    fireEvent.click(screen.getByLabelText(new RegExp(`^${messages.outcomeCompleted}`)));
    fireEvent.change(screen.getByLabelText(messages.decisionNote), { target: { value: "The receipt shows it." } });
    fireEvent.click(screen.getByRole("button", { name: messages.resolve }));
    await waitFor(() => expect(window.location.search).toBe("?queue=disputes"));
    expect(sent).toEqual({ outcome: "completed", note: "The receipt shows it." });
    expect(key).toBeTruthy();
  });

  it("shows a decided report without the form", async () => {
    open("/admin/reports/rpt_1", {
      "/v1/admin/cases/provider_failure_report/rpt_1": () =>
        ok({
          ...detail,
          case: { ...detail.case, id: "rpt_1", type: "provider_failure_report", status: "upheld" },
          dispute: null,
          report: { id: "rpt_1", booking_id: "bkg_1", description: "Nobody was there", attachment_ids: [], status: "upheld", resolution_note: "The shop was closed", created_at: "2026-06-01T09:00:00Z", resolved_at: "2026-06-01T12:00:00Z" },
          outcomes: [],
        }),
    });
    expect(await screen.findByText("Nobody was there")).toBeInTheDocument();
    expect(screen.getByText("The shop was closed")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: messages.resolve })).not.toBeInTheDocument();
  });

  it("says when another admin was faster", async () => {
    open("/admin/disputes/dsp_1", {
      "/v1/admin/cases/dispute/dsp_1": () => ok(detail),
      "/v1/admin/disputes/dsp_1/resolve": () => apiError(409, "INVALID_TRANSITION", "no"),
    });
    fireEvent.click(await screen.findByLabelText(new RegExp(`^${messages.outcomeUpheld}`)));
    fireEvent.change(screen.getByLabelText(messages.decisionNote), { target: { value: "No proof was given." } });
    fireEvent.click(screen.getByRole("button", { name: messages.resolve }));
    expect(await screen.findByText(messages.alreadyResolved)).toBeInTheDocument();
  });
});

describe("provider (ADM-10)", () => {
  it("corrects only what changed, with a reason", async () => {
    let sent: unknown;
    open("/admin/providers/prv_1", {
      "/v1/admin/providers/prv_1": (init) => {
        if (init?.method === "PATCH") {
          sent = bodyOf(init);
          return ok({ ...provider, category: "spa" });
        }
        return ok(provider);
      },
    });
    expect(await screen.findByText("98%")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: messages.correctDetails }));
    const dialog = screen.getByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: messages.save }));
    expect(within(dialog).getByText(messages.nothingChanged)).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText(messages.category), { target: { value: "spa" } });
    fireEvent.change(within(dialog).getByLabelText(messages.correctionReason), { target: { value: "Offers massages only" } });
    fireEvent.click(within(dialog).getByRole("button", { name: messages.save }));
    // The dialog's own list also has a "Spa": look once it is closed.
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.getByText("Spa")).toBeInTheDocument();
    expect(sent).toEqual({ category: "spa", reason: "Offers massages only" });
  });
});
